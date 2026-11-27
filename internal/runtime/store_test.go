package runtime

import (
	"strings"
	"testing"
	"time"

	"github.com/richardwooding/elmsley/internal/patter/ast"
	"github.com/richardwooding/elmsley/internal/patter/interp"
	"github.com/richardwooding/elmsley/internal/patter/parser"
	"github.com/richardwooding/elmsley/internal/stack"
)

func peopleStack() (*stack.Stack, *stack.Background) {
	bg := &stack.Background{ID: "people", Name: "People", Source: "db", Key: "id", Fields: []*stack.Field{
		{Name: "id", Type: stack.Number}, {Name: "name", Type: stack.Text}, {Name: "age", Type: stack.Number},
		{Name: "tags", Type: stack.Text}, {Name: "born", Type: stack.Date},
	}, Seed: []map[string]any{
		{"id": 1, "name": "Ada", "age": 36, "tags": "math,code", "born": "1815-12-10"},
		{"id": 2, "name": "Grace", "age": 85, "tags": "navy,code"},
		{"id": 3, "name": "Edsger", "age": 72, "born": time.Date(1930, 5, 11, 0, 0, 0, 0, time.UTC)},
		{"id": 4, "name": "Alan"},
	}}
	return &stack.Stack{Name: "S", Backgrounds: []*stack.Background{bg}}, bg
}

// query parses `query "people" …` and runs it against the store, with the
// given script variables visible to Eval.
func query(t *testing.T, m *MemStore, bg *stack.Background, src string, vars map[string]interp.Value) (string, error) {
	t.Helper()
	x, errs := parser.ParseExpr([]byte(`query "people" ` + src))
	if len(errs) > 0 {
		t.Fatalf("parse %q: %v", src, errs)
	}
	q := x.(*ast.QueryExpr)
	// eval evaluates e via a tiny function script with vars as parameters.
	eval := func(e ast.Expr) (interp.Value, error) {
		var names []string
		var args []interp.Value
		for k, v := range vars {
			names = append(names, k)
			args = append(args, v)
		}
		srcFn := "function f " + strings.Join(names, ", ") + "\n  return " + exprText(e) + "\nend f\n"
		fn, perrs := parser.ParseFile([]byte(srcFn))
		if len(perrs) > 0 {
			t.Fatalf("eval parse: %v", perrs)
		}
		return interp.New(interp.Options{}).Call(ctx, []*interp.Script{interp.NewScript("q", fn)}, "f", args...)
	}
	limit, offset := interp.Value(interp.Empty{}), interp.Value(interp.Empty{})
	if q.Limit != nil {
		limit, _ = eval(q.Limit)
	}
	if q.Offset != nil {
		offset, _ = eval(q.Offset)
	}
	rows, err := m.List(ctx, bg, &interp.Query{Background: "people", Where: q.Where, OrderBy: q.OrderBy, Limit: limit, Offset: offset, Eval: eval})
	if err != nil {
		return "", err
	}
	var names []string
	for _, r := range rows.Elems {
		names = append(names, interp.FormatText(r.(*interp.Record).Get("name")))
	}
	return strings.Join(names, ","), nil
}

// exprText recovers the source of a small expression for the eval helper.
func exprText(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.NumberLit:
		return e.Raw
	case *ast.StringLit:
		return `"` + e.Value + `"`
	case *ast.ListLit:
		var parts []string
		for _, x := range e.Elems {
			parts = append(parts, exprText(x))
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case *ast.BinaryExpr:
		return "(" + exprText(e.X) + " " + e.Op.String() + " " + exprText(e.Y) + ")"
	case *ast.UnaryExpr:
		if e.Op == ast.OpNot {
			return "not " + exprText(e.X)
		}
		return "-" + exprText(e.X)
	}
	return "empty"
}

func TestMemStoreQueries(t *testing.T) {
	s, bg := peopleStack()
	m := NewMemStore(s)
	vars := map[string]interp.Value{"minimum": interp.Number(70), "who": interp.Text("Ada")}
	tests := []struct{ src, want string }{
		{"", "Ada,Grace,Edsger,Alan"},
		{"where age > 50", "Grace,Edsger"},
		{"where age > minimum", "Grace,Edsger"},
		{"where age >= 72 and age <= 85", "Grace,Edsger"},
		{"where age < 40 or name is \"Alan\"", "Ada,Alan"},
		{"where not (age > 50)", "Ada,Alan"}, // Alan's empty age compares false, so not(false)
		{"where name is who", "Ada"},
		{"where name is not who", "Grace,Edsger,Alan"},
		{"where tags contains \"code\"", "Ada,Grace"},
		{"where name is in [\"Ada\", \"Alan\"]", "Ada,Alan"},
		{"where name is not in [\"Ada\", \"Alan\"]", "Grace,Edsger"},
		{"where age is empty", "Alan"},
		{"where age + 10 > 90", "Grace"},
		{"where age - 1 < 36 and age * 2 > 0 and age / 2 > 0", "Ada"},
		{"where name & \"!\" is \"Ada!\"", "Ada"},
		{"where -age < -80", "Grace"},
		{"where 1 is 1", "Ada,Grace,Edsger,Alan"},
		{"order by name", "Ada,Alan,Edsger,Grace"},
		{"order by age desc", "Grace,Edsger,Ada,Alan"},
		{"order by age", "Alan,Ada,Edsger,Grace"}, // empty first
		{"order by born", "Grace,Alan,Ada,Edsger"},
		{"order by id limit 2", "Ada,Grace"},
		{"order by id limit 2 offset 1", "Grace,Edsger"},
		{"offset 10", ""},
	}
	for _, tt := range tests {
		t.Run(tt.src, func(t *testing.T) {
			got, err := query(t, m, bg, tt.src, vars)
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("got %s, want %s", got, tt.want)
			}
		})
	}
}

func TestMemStoreQueryErrors(t *testing.T) {
	s, bg := peopleStack()
	m := NewMemStore(s)
	tests := []struct{ src, want string }{
		{"where age", "query condition must be true or false, got number"},
		{"where age > \"x\"", "cannot compare number with text"},
		{"where age and true", "`and` needs true or false, got number"},
		{"where age > 0 and age", "`and` needs true or false, got number"},
		{"where not age", "`not` needs true or false"},
		{"where -name > 1", "cannot negate text"},
		{"where age contains 1", "`contains` needs text or a list"},
		{"where name contains 1", "text can only contain text"},
		{"where age / 0 > 1", "division by zero"},
		{"where name + 1 > 1", "`+` needs two numbers"},
		{"where name mod 2 is 0", "`mod` needs two numbers"},
		{"where age mod 2 is 0", "`mod` cannot be used in a query condition"},
		{"where (age is a number)", "cannot be used with a column"},
		{"limit -1", "limit must be a whole number of at least 0"},
		{"offset 1.5", "offset must be a whole number"},
	}
	for _, tt := range tests {
		t.Run(tt.src, func(t *testing.T) {
			_, err := query(t, m, bg, tt.src, nil)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("got %v, want %q", err, tt.want)
			}
		})
	}
}

func TestMemStorePutGetDelete(t *testing.T) {
	s, bg := peopleStack()
	m := NewMemStore(s)

	r, _ := m.Get(ctx, bg, interp.Number(2))
	if r.Get("name") != interp.Text("Grace") || r.Origin != bg {
		t.Fatalf("get = %s", interp.FormatText(r))
	}
	if r.Keys()[0] != "id" || len(r.Keys()) != 5 {
		t.Errorf("record fields = %v", r.Keys())
	}
	if d := r.Get("born"); d != (interp.Empty{}) {
		t.Errorf("missing seed field should be empty, got %v", d)
	}
	r.Set("name", interp.Text("changed"))
	again, _ := m.Get(ctx, bg, interp.Number(2))
	if again.Get("name") != interp.Text("Grace") {
		t.Error("Get should return a copy")
	}
	if missing, _ := m.Get(ctx, bg, interp.Number(99)); missing != nil {
		t.Error("missing key should return nil")
	}

	// Update by key, insert with a new key.
	r.Set("name", interp.Text("Grace H."))
	m.Put(ctx, bg, r)
	if got, _ := m.Get(ctx, bg, interp.Number(2)); got.Get("name") != interp.Text("Grace H.") {
		t.Error("update failed")
	}
	stored, err := m.Put(ctx, bg, newRecord(bg).Set("name", interp.Text("Barbara")))
	if err != nil || stored.Get("id") != interp.Number(5) {
		t.Errorf("insert: %v %v", stored, err)
	}

	m.Delete(ctx, bg, interp.Number(1))
	m.Delete(ctx, bg, interp.Number(99))
	rows, _ := m.List(ctx, bg, nil)
	if len(rows.Elems) != 4 {
		t.Errorf("after delete: %d rows", len(rows.Elems))
	}

	// A text key cannot be generated.
	textBG := &stack.Background{ID: "codes", Source: "db", Key: "code", Fields: []*stack.Field{{Name: "code", Type: stack.Text}}}
	if _, err := m.Put(ctx, textBG, newRecord(textBG)); err == nil || !strings.Contains(err.Error(), "needs a code") {
		t.Errorf("text key: %v", err)
	}
}

func TestValues(t *testing.T) {
	text := &stack.Field{Name: "t", Type: stack.Text}
	num := &stack.Field{Name: "n", Label: "Amount", Type: stack.Number}
	boolean := &stack.Field{Name: "b", Type: stack.Boolean}
	date := &stack.Field{Name: "d", Type: stack.Date}

	for _, tt := range []struct {
		raw  any
		f    *stack.Field
		want string
	}{
		{"hi", text, `"hi"`},
		{"", text, `""`},
		{nil, text, "empty"},
		{" 12.5 ", num, "12.5"},
		{3.0, num, "3"},
		{"", num, "empty"},
		{true, boolean, "true"},
		{"false", boolean, "false"},
		{"2026-11-27", date, "2026-11-27"},
		{"2026-11-27T10:00:00Z", date, "2026-11-27T10:00:00Z"},
		{map[string]any{"b": 1.0, "a": []any{"x", nil, true}}, nil, `{"a":["x",null,true],"b":1}`},
	} {
		v, err := fromInput(tt.raw, tt.f)
		if err != nil {
			t.Errorf("fromInput(%v): %v", tt.raw, err)
			continue
		}
		got := interp.FormatText(v)
		if _, ok := v.(interp.Text); ok {
			got = `"` + got + `"`
		}
		if _, ok := v.(interp.Empty); ok {
			got = "empty"
		}
		if got != tt.want {
			t.Errorf("fromInput(%v) = %s, want %s", tt.raw, got, tt.want)
		}
	}
	for _, tt := range []struct {
		raw  any
		f    *stack.Field
		want string
	}{
		{"x", num, "Amount must be a number"},
		{"maybe", boolean, "b must be boolean"},
		{"soon", date, "d must be a date like 2026-11-27"},
		{1.0, text, "t must be text"},
	} {
		if _, err := fromInput(tt.raw, tt.f); err == nil || err.Error() != tt.want {
			t.Errorf("fromInput(%v): %v, want %q", tt.raw, err, tt.want)
		}
	}

	for _, tt := range []struct {
		v    any
		typ  string
		want interp.Value
	}{
		{nil, stack.Text, interp.Empty{}},
		{int64(3), stack.Number, interp.Number(3)},
		{uint64(4), stack.Number, interp.Number(4)},
		{2.5, stack.Number, interp.Number(2.5)},
		{true, stack.Boolean, interp.Bool(true)},
		{"x", stack.Text, interp.Text("x")},
		{"not a date", stack.Date, interp.Text("not a date")},
		{[]int{1}, stack.Text, interp.Text("[1]")},
	} {
		if got := fromYAML(tt.v, tt.typ); !interp.Equal(got, tt.want) {
			t.Errorf("fromYAML(%v) = %v, want %v", tt.v, got, tt.want)
		}
	}
	if d := fromYAML(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), stack.Date).(interp.Date); d.DateOnly {
		t.Error("a timestamp with a time of day is not date-only")
	}
}
