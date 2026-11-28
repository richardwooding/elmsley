package postgres

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/richardwooding/elmsley/internal/patter/ast"
	"github.com/richardwooding/elmsley/internal/patter/interp"
	"github.com/richardwooding/elmsley/internal/patter/parser"
	"github.com/richardwooding/elmsley/internal/runtime"
	"github.com/richardwooding/elmsley/internal/stack"
)

func people() *stack.Background {
	return &stack.Background{ID: "people", Name: "People", Source: "db", Table: "elmsley_people", Key: "id", Fields: []*stack.Field{
		{Name: "id", Type: stack.Number}, {Name: "name", Type: stack.Text}, {Name: "age", Type: stack.Number},
		{Name: "tags", Type: stack.Text}, {Name: "born", Type: stack.Date},
	}, Seed: []map[string]any{
		{"id": 1, "name": "Ada", "age": 36, "tags": "math,code", "born": "1815-12-10"},
		{"id": 2, "name": "Grace", "age": 85, "tags": "navy,code"},
		{"id": 3, "name": "Edsger", "age": 72, "born": "1930-05-11"},
		{"id": 4, "name": "Alan"},
	}}
}

// parseQuery parses `query "people" <src>` and returns it with an Eval that
// knows the given variables.
func parseQuery(t *testing.T, src string, vars map[string]interp.Value) *interp.Query {
	t.Helper()
	x, errs := parser.ParseExpr([]byte(`query "people" ` + src))
	if len(errs) > 0 {
		t.Fatalf("parse %q: %v", src, errs)
	}
	q := x.(*ast.QueryExpr)
	eval := func(e ast.Expr) (interp.Value, error) {
		switch e := e.(type) {
		case *ast.Ident:
			if v, ok := vars[e.Name]; ok {
				return v, nil
			}
			return nil, fmt.Errorf("%s is not set", e.Name)
		case *ast.NumberLit:
			return interp.Number(e.Value), nil
		case *ast.StringLit:
			return interp.Text(e.Value), nil
		case *ast.EmptyLit:
			return interp.Empty{}, nil
		case *ast.UnaryExpr:
			if n, ok := e.X.(*ast.NumberLit); ok {
				return interp.Number(-n.Value), nil
			}
		case *ast.ListLit:
			l := &interp.List{}
			for _, el := range e.Elems {
				switch el := el.(type) {
				case *ast.StringLit:
					l.Elems = append(l.Elems, interp.Text(el.Value))
				case *ast.NumberLit:
					l.Elems = append(l.Elems, interp.Number(el.Value))
				}
			}
			return l, nil
		}
		return nil, fmt.Errorf("test eval cannot handle %T", e)
	}
	query := &interp.Query{Background: "people", Where: q.Where, OrderBy: q.OrderBy, Limit: interp.Empty{}, Offset: interp.Empty{}, Eval: eval}
	if q.Limit != nil {
		query.Limit, _ = eval(q.Limit)
	}
	if q.Offset != nil {
		query.Offset, _ = eval(q.Offset)
	}
	return query
}

func TestCompileWhere(t *testing.T) {
	vars := map[string]interp.Value{"minimum": interp.Number(70), "who": interp.Text("Ada"), "rate": interp.Number(1.5)}
	tests := []struct {
		where string
		sql   string
		args  string
	}{
		{"age > minimum", `COALESCE("age" > $1, false)`, "[70]"},
		{"age > rate", `COALESCE("age" > $1, false)`, "[1.5]"},
		{"name is who and age >= 30", `(COALESCE("name" = $1, false) AND COALESCE("age" >= $2, false))`, "[Ada 30]"},
		{"name is not who", `("name" IS DISTINCT FROM $1)`, "[Ada]"},
		{"name is age", `("name" IS NOT DISTINCT FROM "age")`, "[]"},
		{"age is empty", `("age" IS NULL OR "age"::text = '')`, "[]"},
		{"empty is not tags", `NOT ("tags" IS NULL OR "tags"::text = '')`, "[]"},
		{"tags contains \"code\"", `COALESCE(strpos("tags", $1) > 0, false)`, "[code]"},
		{"\"Ada Lovelace\" contains name", `COALESCE(strpos($1, "name") > 0, false)`, "[Ada Lovelace]"},
		{"name is in [\"Ada\", \"Alan\"]", `COALESCE("name" = ANY($1), false)`, "[[Ada Alan]]"},
		{"age is not in [1, 2]", `NOT COALESCE("age" = ANY($1), false)`, "[[1 2]]"},
		{"not (age > 50) or name & \"!\" is \"Ada!\"", `(NOT ((COALESCE("age" > $1, false))) OR COALESCE(concat(("name")::text, $2::text) = $3, false))`, "[50 ! Ada!]"},
		{"-age < -80 and age + 1 > 0 and age - 1 > 0 and age * 2 > 0 and age / 2 > 0",
			`((((COALESCE(-("age") < $1, false) AND COALESCE(("age" + $2) > $3, false)) AND COALESCE(("age" - $4) > $5, false)) AND COALESCE(("age" * $6) > $7, false)) AND COALESCE(("age" / $8) > $9, false))`,
			"[-80 1 0 1 0 2 0 2 0]"},
	}
	for _, tt := range tests {
		t.Run(tt.where, func(t *testing.T) {
			q := parseQuery(t, "where "+tt.where, vars)
			b := &sqlBuilder{}
			sql, err := compileWhere(b, q.Where, people(), q.Eval)
			if err != nil {
				t.Fatal(err)
			}
			if sql != tt.sql || fmt.Sprint(b.args) != tt.args {
				t.Errorf("\ngot:  %s %v\nwant: %s %s", sql, b.args, tt.sql, tt.args)
			}
		})
	}

	for where, want := range map[string]string{
		"age mod 2 is 0":        "`mod` cannot be used in a query condition",
		"(age is a number)":     "cannot be used with a column",
		"name is in [\"a\", 1]": "must hold one type of value",
	} {
		q := parseQuery(t, "where "+where, vars)
		if _, err := compileWhere(&sqlBuilder{}, q.Where, people(), q.Eval); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want %q", where, err, want)
		}
	}
	if got := orderSQL(nil, people()); got != ` ORDER BY "id" ASC NULLS FIRST` {
		t.Errorf("default order = %s", got)
	}
	if got := ident("public.my table"); got != `"public"."my table"` {
		t.Errorf("ident = %s", got)
	}
}

func TestToParam(t *testing.T) {
	d := time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)
	for _, tt := range []struct {
		v    interp.Value
		want string
	}{
		{interp.Empty{}, "<nil>"},
		{interp.Number(3), "3 int64"},
		{interp.Number(2.5), "2.5 float64"},
		{interp.Text("x"), "x string"},
		{interp.Bool(true), "true bool"},
		{interp.Date{T: d}, d.String() + " time.Time"},
		{interp.NewList(), "[] []string"},
		{interp.NewList(interp.Number(1), interp.Number(2.5)), "[1 2.5] []float64"},
		{interp.NewList(interp.Bool(true)), "[true] []bool"},
	} {
		p, err := toParam(tt.v)
		if err != nil {
			t.Fatal(err)
		}
		got := fmt.Sprintf("%v %T", p, p)
		if p == nil {
			got = "<nil>"
		}
		if got != tt.want {
			t.Errorf("toParam(%v) = %s, want %s", tt.v, got, tt.want)
		}
	}
	for _, v := range []interp.Value{interp.NewRecord(), interp.NewList(interp.NewList()), interp.NewList(interp.Number(1), interp.Text("x")), interp.NewList(interp.Bool(true), interp.Number(1))} {
		if _, err := toParam(v); err == nil {
			t.Errorf("toParam(%s) should fail", interp.FormatText(v))
		}
	}
}

// ---------------------------------------------------------------------------
// Integration tests against a real database.

// testDB connects to $ELMSLEY_TEST_POSTGRES and creates the people table,
// or skips. Example:
//
//	podman run -d --name elmsley-test-pg -e POSTGRES_PASSWORD=elmsley -e POSTGRES_DB=elmsley -p 127.0.0.1:5437:5432 postgres:17
//	ELMSLEY_TEST_POSTGRES=postgres://postgres:elmsley@127.0.0.1:5437/elmsley go test ./internal/data/postgres
func testDB(t *testing.T) *DB {
	t.Helper()
	url := os.Getenv("ELMSLEY_TEST_POSTGRES")
	if url == "" {
		t.Skip("set ELMSLEY_TEST_POSTGRES to run tests against a real database")
	}
	ctx := context.Background()
	db, err := Open(ctx, "db", url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS elmsley_people`,
		`CREATE TABLE elmsley_people (id serial PRIMARY KEY, name text, age integer, tags text, born date)`,
		`INSERT INTO elmsley_people (id, name, age, tags, born) VALUES
			(1, 'Ada', 36, 'math,code', '1815-12-10'),
			(2, 'Grace', 85, 'navy,code', NULL),
			(3, 'Edsger', 72, NULL, '1930-05-11'),
			(4, 'Alan', NULL, NULL, NULL)`,
		`SELECT setval('elmsley_people_id_seq', 4)`,
	} {
		if _, err := db.pool.Exec(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	return db
}

func names(t *testing.T, l *interp.List) string {
	t.Helper()
	var out []string
	for _, e := range l.Elems {
		out = append(out, interp.FormatText(e.(*interp.Record).Get("name")))
	}
	return strings.Join(out, ",")
}

// TestMatchesMemStore runs the same queries against Postgres and the
// in-memory store, which must agree: a stack behaves the same on seed data
// and on a real database.
func TestMatchesMemStore(t *testing.T) {
	db := testDB(t)
	bg := people()
	mem := runtime.NewMemStore(&stack.Stack{Backgrounds: []*stack.Background{bg}})
	ctx := context.Background()
	vars := map[string]interp.Value{"minimum": interp.Number(70), "who": interp.Text("Ada")}
	for _, src := range []string{
		"",
		"where age > 50",
		"where age > minimum",
		"where age >= 72 and age <= 85",
		"where age < 40 or name is \"Alan\"",
		"where not (age > 50)",
		"where name is who",
		"where name is not who",
		"where tags contains \"code\"",
		"where tags is empty",
		"where tags is not empty",
		"where age is empty",
		"where name is in [\"Ada\", \"Alan\"]",
		"where name is not in [\"Ada\", \"Alan\"]",
		"where age is in [36, 72]",
		"where age + 10 > 90",
		"where -age < -80",
		"where name & \"!\" is \"Ada!\"",
		"order by name",
		"order by age desc",
		"order by age",
		"order by born",
		"order by born desc, name",
		"order by id limit 2",
		"order by id limit 2 offset 1",
		"offset 10",
	} {
		t.Run(src, func(t *testing.T) {
			got, err := db.List(ctx, bg, parseQuery(t, src, vars))
			if err != nil {
				t.Fatal(err)
			}
			want, err := mem.List(ctx, bg, parseQuery(t, src, vars))
			if err != nil {
				t.Fatal(err)
			}
			if names(t, got) != names(t, want) {
				t.Errorf("postgres %s, memory %s", names(t, got), names(t, want))
			}
		})
	}
}

func TestRecordsRoundTrip(t *testing.T) {
	db := testDB(t)
	bg := people()
	ctx := context.Background()

	ada, err := db.Get(ctx, bg, interp.Number(1))
	if err != nil {
		t.Fatal(err)
	}
	born := ada.Get("born").(interp.Date)
	if ada.Get("age") != interp.Number(36) || !born.DateOnly || interp.FormatText(born) != "1815-12-10" || ada.Origin != bg {
		t.Errorf("ada = %s (born date-only %v)", interp.FormatText(ada), born.DateOnly)
	}
	if missing, _ := db.Get(ctx, bg, interp.Number(99)); missing != nil {
		t.Error("missing key should give nil")
	}

	ada.Set("age", interp.Number(37))
	ada.Set("tags", interp.Empty{})
	if _, err := db.Put(ctx, bg, ada); err != nil {
		t.Fatal(err)
	}
	again, _ := db.Get(ctx, bg, interp.Number(1))
	if again.Get("age") != interp.Number(37) || again.Get("tags") != (interp.Empty{}) {
		t.Errorf("after update: %s", interp.FormatText(again))
	}

	// A new record gets its key from the serial column.
	r := runtime.EmptyRecord(bg)
	r.Set("name", interp.Text("Barbara")).Set("age", interp.Number(66)).Set("born", interp.Date{T: time.Date(1939, 11, 3, 0, 0, 0, 0, time.UTC), DateOnly: true})
	stored, err := db.Put(ctx, bg, r)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Get("id") != interp.Number(5) || interp.FormatText(stored.Get("born")) != "1939-11-03" {
		t.Errorf("inserted = %s", interp.FormatText(stored))
	}
	// A record with a key that does not exist yet is inserted with it.
	r = runtime.EmptyRecord(bg).Set("id", interp.Number(50)).Set("name", interp.Text("Margaret"))
	if stored, err := db.Put(ctx, bg, r); err != nil || stored.Get("id") != interp.Number(50) {
		t.Errorf("insert with key: %v %v", stored, err)
	}

	if err := db.Delete(ctx, bg, interp.Number(50)); err != nil {
		t.Fatal(err)
	}
	all, _ := db.List(ctx, bg, nil)
	if names(t, all) != "Ada,Grace,Edsger,Alan,Barbara" {
		t.Errorf("all = %s", names(t, all))
	}

	// Raw SQL with parameters.
	rows, err := db.SQL(ctx, "SELECT name, age, age > $1 AS old, born FROM elmsley_people WHERE id <= $2 ORDER BY id", []interp.Value{interp.Number(50), interp.Number(2)})
	if err != nil {
		t.Fatal(err)
	}
	if got := interp.FormatText(rows); got != `[{"name":"Ada","age":37,"old":false,"born":"1815-12-10"},{"name":"Grace","age":85,"old":true,"born":null}]` {
		t.Errorf("sql = %s", got)
	}

	// Database errors are readable.
	if _, err := db.SQL(ctx, "SELECT nope FROM elmsley_people", nil); err == nil || !strings.Contains(err.Error(), `db: column "nope" does not exist`) {
		t.Errorf("bad sql: %v", err)
	}
	if _, err := db.Put(ctx, bg, runtime.EmptyRecord(bg).Set("id", interp.Number(1)).Set("age", interp.Text("old"))); err == nil {
		t.Error("putting text into an integer column should fail")
	}
}

func TestCheckSchema(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	for _, stmt := range []string{
		`DROP VIEW IF EXISTS elmsley_schema_view`,
		`DROP TABLE IF EXISTS elmsley_schema_test`,
		`CREATE TABLE elmsley_schema_test (id serial PRIMARY KEY, name text, age text, createdat date, token uuid, active boolean)`,
		`CREATE VIEW elmsley_schema_view AS SELECT * FROM elmsley_schema_test`,
	} {
		if _, err := db.pool.Exec(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	bg := func(table string, fields ...*stack.Field) *stack.Background {
		return &stack.Background{ID: "b", Source: "db", Table: table, Key: "id", Fields: append([]*stack.Field{{Name: "id", Type: stack.Number}}, fields...)}
	}
	render := func(ps []SchemaProblem) string {
		var out []string
		for _, p := range ps {
			sev := "error"
			if p.Warning {
				sev = "warning"
			}
			out = append(out, sev+": "+p.Msg)
		}
		return strings.Join(out, "\n")
	}

	// A matching background has no problems, including through a schema-qualified name.
	for _, table := range []string{"elmsley_schema_test", "public.elmsley_schema_test"} {
		ps, err := db.CheckSchema(ctx, bg(table, &stack.Field{Name: "name", Type: stack.Text}, &stack.Field{Name: "createdat", Type: stack.Date}, &stack.Field{Name: "active", Type: stack.Boolean}))
		if err != nil || len(ps) != 0 {
			t.Errorf("%s: %s %v", table, render(ps), err)
		}
	}

	ps, err := db.CheckSchema(ctx, bg("elmsley_schema_test",
		&stack.Field{Name: "age", Type: stack.Number},
		&stack.Field{Name: "createdAt", Type: stack.Date},
		&stack.Field{Name: "missing", Type: stack.Text},
		&stack.Field{Name: "token", Type: stack.Text},
	))
	if err != nil {
		t.Fatal(err)
	}
	want := `error: field age is number, but column elmsley_schema_test.age is text
error: table elmsley_schema_test has no column "createdAt" for field createdAt; it has "createdat" - Postgres folds unquoted names to lower case, so create the column as "createdAt"
error: table elmsley_schema_test has no column "missing" for field missing
error: field token is text, but column elmsley_schema_test.token is uuid`
	if got := render(ps); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}

	// A view has no unique index on the key: a warning, not an error.
	ps, _ = db.CheckSchema(ctx, bg("elmsley_schema_view"))
	if got := render(ps); got != "warning: key id is not a primary key or unique column of elmsley_schema_view, so saving a record could change more than one row" {
		t.Errorf("view: %s", got)
	}
	ps, _ = db.CheckSchema(ctx, bg("nope"))
	if got := render(ps); got != "error: table nope does not exist in db (or has no columns)" {
		t.Errorf("missing table: %s", got)
	}
}

func TestFits(t *testing.T) {
	for _, tt := range []struct {
		field, column string
		want          bool
	}{
		{stack.Number, "integer", true}, {stack.Number, "numeric", true}, {stack.Number, "text", false},
		{stack.Text, "character varying", true}, {stack.Text, "USER-DEFINED", true}, {stack.Text, "uuid", false}, {stack.Text, "jsonb", false},
		{stack.Boolean, "boolean", true}, {stack.Date, "timestamp with time zone", true}, {stack.Date, "text", false},
	} {
		if got := fits(tt.field, tt.column); got != tt.want {
			t.Errorf("fits(%s, %s) = %v", tt.field, tt.column, got)
		}
	}
}
