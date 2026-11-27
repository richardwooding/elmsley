// Package postgres connects stacks to PostgreSQL: it stores the records of
// backgrounds bound to a postgres source, and runs `sql "…"`.
//
// Query conditions become parameterised SQL (see where.go); table and column
// names come from the stack and are always quoted.
package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/richardwooding/elmsley/internal/patter/interp"
	"github.com/richardwooding/elmsley/internal/runtime"
	"github.com/richardwooding/elmsley/internal/stack"
)

// DB is one postgres source.
type DB struct {
	Name string
	pool *pgxpool.Pool
}

// Open connects to the database at url and checks the connection.
func Open(ctx context.Context, name, url string) (*DB, error) {
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		return nil, fmt.Errorf("source %q: %w", name, err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("source %q: %w", name, err)
	}
	return &DB{Name: name, pool: pool}, nil
}

// Close closes the connection pool.
func (d *DB) Close() { d.pool.Close() }

// columns lists bg's fields as quoted SQL columns.
func columns(bg *stack.Background) string {
	cols := make([]string, len(bg.Fields))
	for i, f := range bg.Fields {
		cols[i] = ident(f.Name)
	}
	return strings.Join(cols, ", ")
}

// List returns bg's records matching q, in q's order (key order without q).
func (d *DB) List(ctx context.Context, bg *stack.Background, q *interp.Query) (*interp.List, error) {
	b := &sqlBuilder{}
	sql := "SELECT " + columns(bg) + " FROM " + ident(bg.Table)
	var order string
	if q != nil {
		if q.Where != nil {
			cond, err := compileWhere(b, q.Where, bg, q.Eval)
			if err != nil {
				return nil, err
			}
			sql += " WHERE " + cond
		}
		order = orderSQL(q.OrderBy, bg)
	} else {
		order = orderSQL(nil, bg)
	}
	sql += order
	if q != nil {
		for _, clause := range []struct {
			word string
			v    interp.Value
		}{{"LIMIT", q.Limit}, {"OFFSET", q.Offset}} {
			if _, none := clause.v.(interp.Empty); none || clause.v == nil {
				continue
			}
			n, ok := clause.v.(interp.Number)
			if !ok || n < 0 || float64(n) != float64(int64(n)) {
				return nil, fmt.Errorf("query %s must be a whole number of at least 0, got %s", strings.ToLower(clause.word), interp.FormatText(clause.v))
			}
			sql += " " + clause.word + " " + b.param(int64(n))
		}
	}
	return d.records(ctx, bg, sql, b.args)
}

// Get returns the record with the given key, or nil.
func (d *DB) Get(ctx context.Context, bg *stack.Background, key interp.Value) (*interp.Record, error) {
	k, err := toParam(key)
	if err != nil {
		return nil, err
	}
	rows, err := d.records(ctx, bg, "SELECT "+columns(bg)+" FROM "+ident(bg.Table)+" WHERE "+ident(bg.Key)+" = $1", []any{k})
	if err != nil || len(rows.Elems) == 0 {
		return nil, err
	}
	return rows.Elems[0].(*interp.Record), nil
}

// Put updates the record with r's key, or inserts it. A record with an
// empty key is inserted without one, so the table's default (a serial or
// identity column) supplies it.
func (d *DB) Put(ctx context.Context, bg *stack.Background, r *interp.Record) (*interp.Record, error) {
	key := r.Get(bg.Key)
	_, newRecord := key.(interp.Empty)

	var cols []string
	var args []any
	for _, f := range bg.Fields {
		if f.Name == bg.Key && newRecord {
			continue
		}
		v, err := toParam(r.Get(f.Name))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", f.Name, err)
		}
		cols = append(cols, ident(f.Name))
		args = append(args, v)
	}

	if !newRecord {
		sets := make([]string, 0, len(cols))
		updateArgs := []any{}
		for i, c := range cols {
			if c == ident(bg.Key) {
				continue
			}
			updateArgs = append(updateArgs, args[i])
			sets = append(sets, fmt.Sprintf("%s = $%d", c, len(updateArgs)))
		}
		k, _ := toParam(key)
		updateArgs = append(updateArgs, k)
		if len(sets) > 0 {
			tag, err := d.pool.Exec(ctx, fmt.Sprintf("UPDATE %s SET %s WHERE %s = $%d",
				ident(bg.Table), strings.Join(sets, ", "), ident(bg.Key), len(updateArgs)), updateArgs...)
			if err != nil {
				return nil, d.wrap(err)
			}
			if tag.RowsAffected() > 0 {
				return d.Get(ctx, bg, key)
			}
		}
	}

	params := make([]string, len(cols))
	for i := range cols {
		params[i] = fmt.Sprintf("$%d", i+1)
	}
	sql := fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s) RETURNING %s",
		ident(bg.Table), strings.Join(cols, ", "), strings.Join(params, ", "), ident(bg.Key))
	if len(cols) == 0 {
		sql = fmt.Sprintf("INSERT INTO %s DEFAULT VALUES RETURNING %s", ident(bg.Table), ident(bg.Key))
	}
	var newKey any
	if err := d.pool.QueryRow(ctx, sql, args...).Scan(&newKey); err != nil {
		return nil, d.wrap(err)
	}
	return d.Get(ctx, bg, runtime.FieldValue(normalize(newKey), bg.Field(bg.Key).Type))
}

// Delete removes the record with the given key, if present.
func (d *DB) Delete(ctx context.Context, bg *stack.Background, key interp.Value) error {
	k, err := toParam(key)
	if err != nil {
		return err
	}
	_, err = d.pool.Exec(ctx, "DELETE FROM "+ident(bg.Table)+" WHERE "+ident(bg.Key)+" = $1", k)
	return d.wrap(err)
}

// SQL runs a statement written in a script and returns its rows as records
// named after the result columns.
func (d *DB) SQL(ctx context.Context, query string, args []interp.Value) (*interp.List, error) {
	params := make([]any, len(args))
	for i, a := range args {
		p, err := toParam(a)
		if err != nil {
			return nil, fmt.Errorf("parameter $%d: %w", i+1, err)
		}
		params[i] = p
	}
	rows, err := d.pool.Query(ctx, query, params...)
	if err != nil {
		return nil, d.wrap(err)
	}
	defer rows.Close()
	fields := rows.FieldDescriptions()
	out := &interp.List{}
	for rows.Next() {
		vals, err := rows.Values()
		if err != nil {
			return nil, d.wrap(err)
		}
		r := interp.NewRecord()
		for i, f := range fields {
			r.Set(f.Name, convert(vals[i], f.DataTypeOID, ""))
		}
		out.Elems = append(out.Elems, r)
	}
	return out, d.wrap(rows.Err())
}

// records runs a SELECT of bg's columns and builds its records.
func (d *DB) records(ctx context.Context, bg *stack.Background, sql string, args []any) (*interp.List, error) {
	rows, err := d.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, d.wrap(err)
	}
	defer rows.Close()
	fields := rows.FieldDescriptions()
	out := &interp.List{}
	for rows.Next() {
		vals, err := rows.Values()
		if err != nil {
			return nil, d.wrap(err)
		}
		r := runtime.EmptyRecord(bg)
		for i, f := range bg.Fields {
			r.Set(f.Name, convert(vals[i], fields[i].DataTypeOID, f.Type))
		}
		out.Elems = append(out.Elems, r)
	}
	return out, d.wrap(rows.Err())
}

// convert turns a value from pgx into a Patter value. typ is the field's
// type, or "" for results of `sql`.
func convert(v any, oid uint32, typ string) interp.Value {
	v = normalize(v)
	if typ == "" {
		switch v.(type) {
		case float64:
			typ = stack.Number
		case bool:
			typ = stack.Boolean
		default:
			typ = stack.Text
		}
	}
	val := runtime.FieldValue(v, typ)
	if d, ok := val.(interp.Date); ok && oid == pgtype.DateOID {
		d.DateOnly = true
		return d
	}
	return val
}

// normalize converts driver-specific numbers to float64.
func normalize(v any) any {
	switch n := v.(type) {
	case int16:
		return float64(n)
	case int32:
		return float64(n)
	case int64:
		return float64(n)
	case float32:
		return float64(n)
	case pgtype.Numeric:
		f, err := n.Float64Value()
		if err != nil || !f.Valid {
			return nil
		}
		return f.Float64
	}
	return v
}

// wrap makes database errors readable in scripts and the UI.
func (d *DB) wrap(err error) error {
	if err == nil {
		return nil
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return fmt.Errorf("%s: %s", d.Name, pgErr.Message)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("%s: no rows", d.Name)
	}
	return fmt.Errorf("%s: %w", d.Name, err)
}
