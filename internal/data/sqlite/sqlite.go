// Package sqlite keeps a stack's records in a local SQLite file: the store
// for serving a stack without a database and for desktop apps. Each bound
// background has a table, created and seeded from the stack's seed data the
// first time it is used, which follows the stack as fields are added. The
// driver (modernc.org/sqlite) is pure Go, so builds stay free of cgo.
package sqlite

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite" // registers the "sqlite" driver

	"github.com/richardwooding/elmsley/internal/data/sqlwhere"
	"github.com/richardwooding/elmsley/internal/patter/interp"
	"github.com/richardwooding/elmsley/internal/runtime"
	"github.com/richardwooding/elmsley/internal/stack"
)

// dateLayout stores dates as fixed-width UTC text, so they compare and sort
// as text; calendar days are at midnight UTC.
const dateLayout = "2006-01-02T15:04:05Z"

// DB is a stack's records in one SQLite file. It is safe for concurrent
// use, and other processes (serve and mcp, say) may share the file.
type DB struct {
	db *sql.DB

	mu     sync.Mutex
	shapes map[string]string // background ID → the field list its table was last made to fit
}

var _ runtime.Store = (*DB)(nil)

// Open opens (or creates) the SQLite file at path. Writes begin at once
// (_txlock=immediate): a transaction that read first and then wrote could
// not wait for another process's write to finish, and would fail as busy.
func Open(path string) (*DB, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_txlock=immediate")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // one writer at a time in this process; others wait on the busy timeout
	// One row per table: the sample data it was filled from (seed_hash), and
	// whether people have changed it since (touched).
	for _, stmt := range []string{
		`CREATE TABLE IF NOT EXISTS elmsley_tables (background TEXT PRIMARY KEY, seeded INTEGER NOT NULL)`,
		`ALTER TABLE elmsley_tables ADD COLUMN seed_hash TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE elmsley_tables ADD COLUMN touched INTEGER NOT NULL DEFAULT 0`,
	} {
		if _, err := db.Exec(stmt); err != nil && !strings.Contains(err.Error(), "duplicate column") {
			db.Close()
			return nil, fmt.Errorf("%s: %v", path, err)
		}
	}
	return &DB{db: db, shapes: map[string]string{}}, nil
}

// Close closes the file.
func (d *DB) Close() error { return d.db.Close() }

// tableName is bg's table: its table setting (kept when a stack moves to
// Postgres), or bg_<id>.
func tableName(bg *stack.Background) string {
	if bg.Table != "" {
		return bg.Table
	}
	return "bg_" + bg.ID
}

// table is the SQL name of bg's table.
func table(bg *stack.Background) string { return ident(tableName(bg)) }

func ident(name string) string { return `"` + strings.ReplaceAll(name, `"`, `""`) + `"` }

// affinity is the column type for a field type: numbers keep whole values
// whole (NUMERIC), booleans are 0 or 1, dates text.
func affinity(typ string) string {
	switch typ {
	case stack.Number:
		return "NUMERIC"
	case stack.Boolean:
		return "INTEGER"
	}
	return "TEXT"
}

// ensure makes bg's table fit its fields: created and seeded the first time,
// given a column for each new field. Columns of removed fields stay, unused.
// A table no one has changed follows its sample data: when the seed changes
// (the AI or a person rewrote it), its rows are replaced with the new one.
// Records people have saved or deleted are never replaced.
func (d *DB) ensure(ctx context.Context, bg *stack.Background) error {
	var shape strings.Builder
	shape.WriteString(bg.Key)
	for _, f := range bg.Fields {
		shape.WriteString("," + f.Name + ":" + f.Type)
	}
	hash := seedHash(bg.Seed)
	d.mu.Lock()
	defer d.mu.Unlock()
	shape.WriteString("@" + tableName(bg) + "#" + hash)
	if d.shapes[bg.ID] == shape.String() {
		return nil
	}
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	cols := make([]string, len(bg.Fields))
	for i, f := range bg.Fields {
		cols[i] = ident(f.Name) + " " + affinity(f.Type)
	}
	if _, err := tx.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS "+table(bg)+" ("+strings.Join(cols, ", ")+")"); err != nil {
		return err
	}
	have := map[string]bool{}
	rows, err := tx.QueryContext(ctx, "SELECT name FROM pragma_table_info(?)", tableName(bg))
	if err != nil {
		return err
	}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return err
		}
		have[name] = true
	}
	rows.Close()
	for _, f := range bg.Fields {
		if !have[f.Name] {
			if _, err := tx.ExecContext(ctx, "ALTER TABLE "+table(bg)+" ADD COLUMN "+ident(f.Name)+" "+affinity(f.Type)); err != nil {
				return err
			}
		}
	}
	fill := func() error {
		for _, row := range bg.Seed {
			r := runtime.EmptyRecord(bg)
			for _, f := range bg.Fields {
				if v, ok := row[f.Name]; ok {
					r.Set(f.Name, runtime.FieldValue(v, f.Type))
				}
			}
			if err := insert(ctx, tx, bg, r); err != nil {
				return err
			}
		}
		return nil
	}
	var oldHash string
	var touched int
	err = tx.QueryRowContext(ctx, "SELECT seed_hash, touched FROM elmsley_tables WHERE background = ?", tableName(bg)).Scan(&oldHash, &touched)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		if err := fill(); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO elmsley_tables (background, seeded, seed_hash) VALUES (?, 1, ?)", tableName(bg), hash); err != nil {
			return err
		}
	case err != nil:
		return err
	case oldHash == "":
		// Filled before seeds were tracked: remember this one, change nothing.
		if _, err := tx.ExecContext(ctx, "UPDATE elmsley_tables SET seed_hash = ? WHERE background = ?", hash, tableName(bg)); err != nil {
			return err
		}
	case touched == 0 && oldHash != hash:
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+table(bg)); err != nil {
			return err
		}
		if err := fill(); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE elmsley_tables SET seed_hash = ? WHERE background = ?", hash, tableName(bg)); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	d.shapes[bg.ID] = shape.String()
	return nil
}

func columns(bg *stack.Background) string {
	cols := make([]string, len(bg.Fields))
	for i, f := range bg.Fields {
		cols[i] = ident(f.Name)
	}
	return strings.Join(cols, ", ")
}

type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func insert(ctx context.Context, x execer, bg *stack.Background, r *interp.Record) error {
	marks := make([]string, len(bg.Fields))
	args := make([]any, len(bg.Fields))
	for i, f := range bg.Fields {
		marks[i] = "?"
		v, err := toParam(r.Get(f.Name))
		if err != nil {
			return fmt.Errorf("%s: %v", f.Name, err)
		}
		args[i] = v
	}
	_, err := x.ExecContext(ctx, "INSERT INTO "+table(bg)+" ("+columns(bg)+") VALUES ("+strings.Join(marks, ", ")+")", args...)
	return err
}

// List returns bg's records matching q, in q's order (key order without q).
func (d *DB) List(ctx context.Context, bg *stack.Background, q *interp.Query) (*interp.List, error) {
	if err := d.ensure(ctx, bg); err != nil {
		return nil, err
	}
	b := &sqlwhere.Builder{D: dialect{}}
	query := "SELECT " + columns(bg) + " FROM " + table(bg)
	if q != nil && q.Where != nil {
		cond, err := b.Where(q.Where, bg, q.Eval)
		if err != nil {
			return nil, err
		}
		query += " WHERE " + cond
	}
	if q != nil {
		query += sqlwhere.Order(dialect{}, q.OrderBy, bg)
	} else {
		query += sqlwhere.Order(dialect{}, nil, bg)
	}
	if q != nil {
		limit, err := whole(q.Limit, "limit")
		if err != nil {
			return nil, err
		}
		offset, err := whole(q.Offset, "offset")
		if err != nil {
			return nil, err
		}
		if limit >= 0 || offset > 0 {
			query += " LIMIT " + b.Param(limit) + " OFFSET " + b.Param(max(offset, 0))
		}
	}
	return d.records(ctx, bg, query, b.Args)
}

// whole is a limit or offset as a number: -1 for none.
func whole(v interp.Value, what string) (int64, error) {
	if _, none := v.(interp.Empty); none || v == nil {
		return -1, nil
	}
	n, ok := v.(interp.Number)
	if !ok || n < 0 || float64(n) != math.Trunc(float64(n)) {
		return 0, fmt.Errorf("query %s must be a whole number of at least 0, got %s", what, interp.FormatText(v))
	}
	return int64(n), nil
}

// Get returns the record with the given key, or nil.
func (d *DB) Get(ctx context.Context, bg *stack.Background, key interp.Value) (*interp.Record, error) {
	if err := d.ensure(ctx, bg); err != nil {
		return nil, err
	}
	k, err := toParam(key)
	if err != nil {
		return nil, err
	}
	l, err := d.records(ctx, bg, "SELECT "+columns(bg)+" FROM "+table(bg)+" WHERE "+ident(bg.Key)+" = ? LIMIT 1", []any{k})
	if err != nil || len(l.Elems) == 0 {
		return nil, err
	}
	return l.Elems[0].(*interp.Record), nil
}

// Put inserts or updates a record by key. A new record of a background
// with a number key gets the next number.
func (d *DB) Put(ctx context.Context, bg *stack.Background, r *interp.Record) (*interp.Record, error) {
	if err := d.ensure(ctx, bg); err != nil {
		return nil, err
	}
	stored := runtime.EmptyRecord(bg)
	for _, f := range bg.Fields {
		stored.Set(f.Name, r.Get(f.Name))
	}
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, isEmpty := stored.Get(bg.Key).(interp.Empty); isEmpty {
		if f := bg.Field(bg.Key); f == nil || f.Type != stack.Number {
			return nil, fmt.Errorf("a new %s record needs a %s before it can be saved", bg.ID, bg.Key)
		}
		var next float64
		if err := tx.QueryRowContext(ctx, "SELECT COALESCE(MAX("+ident(bg.Key)+"), 0) + 1 FROM "+table(bg)).Scan(&next); err != nil {
			return nil, err
		}
		stored.Set(bg.Key, interp.Number(math.Max(1, math.Floor(next))))
	}
	k, err := toParam(stored.Get(bg.Key))
	if err != nil {
		return nil, err
	}
	sets := make([]string, len(bg.Fields))
	args := make([]any, 0, len(bg.Fields)+1)
	for i, f := range bg.Fields {
		sets[i] = ident(f.Name) + " = ?"
		v, err := toParam(stored.Get(f.Name))
		if err != nil {
			return nil, fmt.Errorf("%s: %v", f.Name, err)
		}
		args = append(args, v)
	}
	res, err := tx.ExecContext(ctx, "UPDATE "+table(bg)+" SET "+strings.Join(sets, ", ")+" WHERE "+ident(bg.Key)+" = ?", append(args, k)...)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if err := insert(ctx, tx, bg, stored); err != nil {
			return nil, err
		}
	}
	if err := touch(ctx, tx, bg); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return d.Get(ctx, bg, stored.Get(bg.Key))
}

// Delete removes the record with the given key, if there is one.
func (d *DB) Delete(ctx context.Context, bg *stack.Background, key interp.Value) error {
	if err := d.ensure(ctx, bg); err != nil {
		return err
	}
	k, err := toParam(key)
	if err != nil {
		return err
	}
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "DELETE FROM "+table(bg)+" WHERE "+ident(bg.Key)+" = ?", k); err != nil {
		return err
	}
	if err := touch(ctx, tx, bg); err != nil {
		return err
	}
	return tx.Commit()
}

// touch marks bg's table as changed by people, so new sample data no
// longer replaces it.
func touch(ctx context.Context, x execer, bg *stack.Background) error {
	_, err := x.ExecContext(ctx, "UPDATE elmsley_tables SET touched = 1 WHERE background = ?", tableName(bg))
	return err
}

// seedHash fingerprints sample records (JSON sorts map keys, so equal
// records hash alike).
func seedHash(seed []map[string]any) string {
	data, _ := json.Marshal(seed)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:8])
}

func (d *DB) records(ctx context.Context, bg *stack.Background, query string, args []any) (*interp.List, error) {
	rows, err := d.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := &interp.List{}
	vals := make([]any, len(bg.Fields))
	ptrs := make([]any, len(bg.Fields))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	for rows.Next() {
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		r := runtime.EmptyRecord(bg)
		for i, f := range bg.Fields {
			r.Set(f.Name, fromColumn(vals[i], f.Type))
		}
		out.Elems = append(out.Elems, r)
	}
	return out, rows.Err()
}

// fromColumn is a stored value as a value of a field of type typ.
func fromColumn(v any, typ string) interp.Value {
	switch v := v.(type) {
	case nil:
		return interp.Empty{}
	case []byte:
		return fromColumn(string(v), typ)
	case int64:
		if typ == stack.Boolean {
			return interp.Bool(v != 0)
		}
		if typ == stack.Text {
			return interp.Text(fmt.Sprint(v))
		}
		return interp.Number(v)
	case float64:
		if typ == stack.Text {
			return interp.Text(interp.FormatText(interp.Number(v)))
		}
		return interp.Number(v)
	case string:
		if typ == stack.Date {
			if t, err := time.Parse(dateLayout, v); err == nil {
				return interp.Date{T: t, DateOnly: t.Hour() == 0 && t.Minute() == 0 && t.Second() == 0}
			}
		}
		return runtime.FieldValue(v, typ)
	}
	return runtime.FieldValue(v, typ)
}

// toParam is a value as SQLite stores it.
func toParam(v interp.Value) (any, error) {
	switch v := v.(type) {
	case nil, interp.Empty:
		return nil, nil
	case interp.Text:
		return string(v), nil
	case interp.Number:
		f := float64(v)
		if f == math.Trunc(f) && math.Abs(f) < 1<<53 {
			return int64(f), nil
		}
		return f, nil
	case interp.Bool:
		if v {
			return int64(1), nil
		}
		return int64(0), nil
	case interp.Date:
		return v.T.UTC().Format(dateLayout), nil
	case *interp.List:
		elems := make([]any, len(v.Elems))
		for i, e := range v.Elems {
			p, err := toParam(e)
			if err != nil {
				return nil, err
			}
			elems[i] = p
		}
		data, err := json.Marshal(elems)
		return string(data), err
	}
	return nil, fmt.Errorf("a %s cannot be stored", v.TypeName())
}

// SQL runs a script's own SQL with its parameters ($1, $2, … as in
// Postgres) and returns the rows as records: numbers, text, and empty for
// NULL.
func (d *DB) SQL(ctx context.Context, query string, args []interp.Value) (*interp.List, error) {
	params := make([]any, len(args))
	for i, a := range args {
		p, err := toParam(a)
		if err != nil {
			return nil, fmt.Errorf("parameter $%d: %w", i+1, err)
		}
		params[i] = p
	}
	rows, err := d.db.QueryContext(ctx, numbered(query), params...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	out := &interp.List{}
	vals := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	for rows.Next() {
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		r := interp.NewRecord()
		for i, c := range cols {
			switch v := vals[i].(type) {
			case nil:
				r.Set(c, interp.Empty{})
			case int64:
				r.Set(c, interp.Number(v))
			case float64:
				r.Set(c, interp.Number(v))
			case []byte:
				r.Set(c, interp.Text(v))
			default:
				r.Set(c, interp.Text(fmt.Sprint(v)))
			}
		}
		out.Elems = append(out.Elems, r)
	}
	return out, rows.Err()
}

// numbered rewrites Postgres's $1, $2 … placeholders as SQLite's ?1, ?2 …,
// leaving quoted text and identifiers alone.
func numbered(query string) string {
	var b strings.Builder
	var quote rune
	for i, r := range query {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			}
		case r == '\'' || r == '"':
			quote = r
		case r == '$' && i+1 < len(query) && query[i+1] >= '0' && query[i+1] <= '9':
			b.WriteByte('?')
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// dialect is SQLite's SQL for the shared query compiler.
type dialect struct{}

func (dialect) Placeholder(int) string            { return "?" }
func (dialect) Ident(name string) string          { return ident(name) }
func (dialect) Param(v interp.Value) (any, error) { return toParam(v) }
func (dialect) AsText(sql string) string          { return "CAST(" + sql + " AS TEXT)" }
func (dialect) InList(item, list string) string {
	return item + " IN (SELECT value FROM json_each(" + list + "))"
}
func (dialect) Position(haystack, needle string) string {
	return "instr(" + haystack + ", " + needle + ")"
}
func (dialect) Same(a, b string) string      { return "(" + a + " IS " + b + ")" }
func (dialect) Different(a, b string) string { return "(" + a + " IS NOT " + b + ")" }
