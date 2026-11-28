package postgres

import (
	"context"
	"fmt"
	"strings"

	"github.com/richardwooding/elmsley/internal/stack"
)

// SchemaProblem is a mismatch between a background and its table.
type SchemaProblem struct {
	Warning bool // false: an error
	Msg     string
}

// columnTypes lists the column types each field type can read, as
// information_schema reports them (data_type). Anything else would come back
// from the driver as a value of another kind (a uuid as bytes, json as a
// map), so it is reported.
var columnTypes = map[string][]string{
	stack.Number:  {"smallint", "integer", "bigint", "numeric", "real", "double precision"},
	stack.Text:    {"text", "character varying", "character", "name", "USER-DEFINED"}, // USER-DEFINED: enums, citext
	stack.Boolean: {"boolean"},
	stack.Date:    {"date", "timestamp without time zone", "timestamp with time zone"},
}

// CheckSchema compares a background bound to this database with its table:
// the table must exist, every field must have a column of a suitable type,
// and the key should be unique.
func (d *DB) CheckSchema(ctx context.Context, bg *stack.Background) ([]SchemaProblem, error) {
	schema, table := "", bg.Table
	if i := strings.LastIndex(bg.Table, "."); i >= 0 {
		schema, table = bg.Table[:i], bg.Table[i+1:]
	}
	rows, err := d.pool.Query(ctx, `
		SELECT column_name, data_type
		FROM information_schema.columns
		WHERE table_schema = COALESCE(NULLIF($1, ''), current_schema()) AND table_name = $2`, schema, table)
	if err != nil {
		return nil, d.wrap(err)
	}
	columns := map[string]string{}
	for rows.Next() {
		var name, typ string
		if err := rows.Scan(&name, &typ); err != nil {
			rows.Close()
			return nil, d.wrap(err)
		}
		columns[name] = typ
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, d.wrap(err)
	}
	if len(columns) == 0 {
		return []SchemaProblem{{Msg: fmt.Sprintf("table %s does not exist in %s (or has no columns)", bg.Table, d.Name)}}, nil
	}

	var problems []SchemaProblem
	for _, f := range bg.Fields {
		typ, ok := columns[f.Name]
		if !ok {
			msg := fmt.Sprintf("table %s has no column %q for field %s", bg.Table, f.Name, f.Name)
			if lower := strings.ToLower(f.Name); lower != f.Name {
				if _, ok := columns[lower]; ok {
					msg += fmt.Sprintf(`; it has %q - Postgres folds unquoted names to lower case, so create the column as "%s"`, lower, f.Name)
				}
			}
			problems = append(problems, SchemaProblem{Msg: msg})
			continue
		}
		if !fits(f.Type, typ) {
			problems = append(problems, SchemaProblem{Msg: fmt.Sprintf("field %s is %s, but column %s.%s is %s", f.Name, f.Type, bg.Table, f.Name, typ)})
		}
	}

	if _, ok := columns[bg.Key]; ok {
		var unique bool
		err := d.pool.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM pg_index i
				JOIN pg_attribute a ON a.attrelid = i.indrelid AND a.attnum = i.indkey[0]
				WHERE i.indrelid = $1::regclass AND (i.indisunique OR i.indisprimary)
				  AND i.indnkeyatts = 1 AND a.attname = $2)`, ident(bg.Table), bg.Key).Scan(&unique)
		if err != nil {
			return nil, d.wrap(err)
		}
		if !unique {
			problems = append(problems, SchemaProblem{Warning: true, Msg: fmt.Sprintf(
				"key %s is not a primary key or unique column of %s, so saving a record could change more than one row", bg.Key, bg.Table)})
		}
	}
	return problems, nil
}

func fits(fieldType, columnType string) bool {
	for _, t := range columnTypes[fieldType] {
		if t == columnType {
			return true
		}
	}
	return false
}
