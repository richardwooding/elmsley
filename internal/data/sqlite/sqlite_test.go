package sqlite

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/richardwooding/elmsley/internal/data/storetest"
	"github.com/richardwooding/elmsley/internal/patter/interp"
	"github.com/richardwooding/elmsley/internal/runtime"
	"github.com/richardwooding/elmsley/internal/stack"
)

var ctx = context.Background()

func open(t *testing.T, path string) *DB {
	t.Helper()
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

// SQLite answers every query as the in-memory store does.
func TestMatchesMemStore(t *testing.T) {
	storetest.Conformance(t, open(t, filepath.Join(t.TempDir(), "data.db")), storetest.People())
}

func TestRecordsPersist(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.db")
	bg := storetest.People()
	db := open(t, path)

	ada, err := db.Get(ctx, bg, interp.Number(1))
	if err != nil {
		t.Fatal(err)
	}
	born := ada.Get("born").(interp.Date)
	if ada.Get("age") != interp.Number(36) || !born.DateOnly || interp.FormatText(born) != "1815-12-10" || ada.Origin != bg {
		t.Errorf("ada = %s (born date-only %v)", interp.FormatText(ada), born.DateOnly)
	}
	if missing, _ := db.Get(ctx, bg, interp.Number(99)); missing != nil {
		t.Error("a missing key should give nil")
	}

	ada.Set("age", interp.Number(37.5)).Set("tags", interp.Empty{})
	if _, err := db.Put(ctx, bg, ada); err != nil {
		t.Fatal(err)
	}
	r := runtime.EmptyRecord(bg).Set("name", interp.Text("Barbara")).Set("born", interp.Date{T: time.Date(1939, 11, 3, 0, 0, 0, 0, time.UTC), DateOnly: true})
	stored, err := db.Put(ctx, bg, r)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Get("id") != interp.Number(5) {
		t.Errorf("a new record's key = %s, want 5", interp.FormatText(stored.Get("id")))
	}
	if err := db.Delete(ctx, bg, interp.Number(2)); err != nil {
		t.Fatal(err)
	}
	db.Close()

	// Reopened, the changes are there and the seed is not added again.
	again := open(t, path)
	all, err := again.List(ctx, bg, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := storetest.Names(all); got != "Ada,Edsger,Alan,Barbara" {
		t.Errorf("after reopening: %s", got)
	}
	a, _ := again.Get(ctx, bg, interp.Number(1))
	if a.Get("age") != interp.Number(37.5) || a.Get("tags") != (interp.Empty{}) {
		t.Errorf("ada after reopening = %s", interp.FormatText(a))
	}
	b, _ := again.Get(ctx, bg, interp.Number(5))
	if d, ok := b.Get("born").(interp.Date); !ok || !d.DateOnly || interp.FormatText(d) != "1939-11-03" {
		t.Errorf("barbara's born = %#v", b.Get("born"))
	}
}

// Every field type and an instant round-trip; a text key must be given.
func TestValues(t *testing.T) {
	bg := &stack.Background{ID: "things", Key: "code", Fields: []*stack.Field{
		{Name: "code", Type: stack.Text}, {Name: "done", Type: stack.Boolean},
		{Name: "count", Type: stack.Number}, {Name: "at", Type: stack.Date},
	}}
	db := open(t, filepath.Join(t.TempDir(), "data.db"))
	at := time.Date(2026, 12, 6, 14, 30, 5, 0, time.UTC)
	r := runtime.EmptyRecord(bg).Set("code", interp.Text("a-1")).Set("done", interp.Bool(true)).Set("count", interp.Number(-2.25)).Set("at", interp.Date{T: at})
	if _, err := db.Put(ctx, bg, r); err != nil {
		t.Fatal(err)
	}
	got, err := db.Get(ctx, bg, interp.Text("a-1"))
	if err != nil || got == nil {
		t.Fatalf("get: %v, %v", got, err)
	}
	if got.Get("done") != interp.Bool(true) || got.Get("count") != interp.Number(-2.25) {
		t.Errorf("got %s", interp.FormatText(got))
	}
	if d, ok := got.Get("at").(interp.Date); !ok || d.DateOnly || !d.T.Equal(at) {
		t.Errorf("at = %#v, want the instant %v", got.Get("at"), at)
	}
	done, err := db.List(ctx, bg, storetestQuery(t, bg, "where done is true"))
	if err != nil || len(done.Elems) != 1 {
		t.Errorf("where done: %v, %v", done, err)
	}
	if _, err := db.Put(ctx, bg, runtime.EmptyRecord(bg)); err == nil || err.Error() != "a new things record needs a code before it can be saved" {
		t.Errorf("no key: %v", err)
	}
}

// storetestQuery parses a condition over bg.
func storetestQuery(t *testing.T, bg *stack.Background, src string) *interp.Query {
	t.Helper()
	q := storetest.ParseQuery(t, src, nil)
	q.Background = bg.ID
	return q
}

// The table follows the stack: a new background is made and seeded, a new
// field added, a removed one ignored, a changed type read as the new one.
func TestSchemaFollowsStack(t *testing.T) {
	db := open(t, filepath.Join(t.TempDir(), "data.db"))
	bg := storetest.People()
	if _, err := db.List(ctx, bg, nil); err != nil {
		t.Fatal(err)
	}
	newer := storetest.People()
	newer.Fields = append(newer.Fields[:3:3], &stack.Field{Name: "tags", Type: stack.Text}, &stack.Field{Name: "email", Type: stack.Text})
	newer.Fields = append(newer.Fields[:1], newer.Fields[2:]...) // name removed
	newer.Fields = append(newer.Fields, &stack.Field{Name: "name", Type: stack.Text})
	r, err := db.Get(ctx, newer, interp.Number(1))
	if err != nil {
		t.Fatal(err)
	}
	if r.Get("email") != (interp.Empty{}) || interp.FormatText(r.Get("name")) != "Ada" {
		t.Errorf("after adding email: %s", interp.FormatText(r))
	}
	r.Set("email", interp.Text("ada@example.com"))
	if _, err := db.Put(ctx, newer, r); err != nil {
		t.Fatal(err)
	}
	// age as text now: read as the new type.
	asText := storetest.People()
	asText.Fields[2] = &stack.Field{Name: "age", Type: stack.Text}
	a, _ := db.Get(ctx, asText, interp.Number(1))
	if a.Get("age") != interp.Text("36") {
		t.Errorf("age as text = %#v", a.Get("age"))
	}
	// A background added later is seeded on first use, once.
	other := &stack.Background{ID: "pets", Key: "id", Fields: []*stack.Field{{Name: "id", Type: stack.Number}, {Name: "name", Type: stack.Text}},
		Seed: []map[string]any{{"id": 1, "name": "Rex"}}}
	for range 2 {
		l, err := db.List(ctx, other, nil)
		if err != nil || storetest.Names(l) != "Rex" {
			t.Fatalf("pets = %v, %v", l, err)
		}
	}
}

// Two handles on one file, as serve and mcp would hold, both write.
func TestSharedFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.db")
	bg := storetest.People()
	a, b := open(t, path), open(t, path)
	var wg sync.WaitGroup
	errs := make(chan error, 40)
	for i := range 20 {
		for _, db := range []*DB{a, b} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				r := runtime.EmptyRecord(bg).Set("name", interp.Text("n"+interp.FormatText(interp.Number(i))))
				if _, err := db.Put(ctx, bg, r); err != nil {
					errs <- err
				}
			}()
		}
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	all, _ := a.List(ctx, bg, nil)
	if len(all.Elems) != 44 {
		t.Errorf("%d records, want 4 seeded and 40 added", len(all.Elems))
	}
}

// A background's table setting names its table, as Postgres would need.
func TestTableName(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.db")
	bg := storetest.People()
	bg.Table = "people"
	db := open(t, path)
	if _, err := db.List(ctx, bg, nil); err != nil {
		t.Fatal(err)
	}
	l, err := db.SQL(ctx, "select name from people where age > $1 order by $2 desc", []interp.Value{interp.Number(50), interp.Text("ignored")})
	if err != nil {
		t.Fatal(err)
	}
	if got := storetest.Names(l); got != "Grace,Edsger" && got != "Edsger,Grace" {
		t.Errorf("sql: %s", got)
	}
}

// A script's SQL: $n parameters, text and numbers back, NULL as empty;
// quoted dollars are left alone.
func TestSQL(t *testing.T) {
	db := open(t, filepath.Join(t.TempDir(), "data.db"))
	if _, err := db.List(ctx, storetest.People(), nil); err != nil {
		t.Fatal(err)
	}
	l, err := db.SQL(ctx, `select name, age, tags, '$1 off' as note from bg_people where name = $1`, []interp.Value{interp.Text("Edsger")})
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Elems) != 1 {
		t.Fatalf("%d rows", len(l.Elems))
	}
	r := l.Elems[0].(*interp.Record)
	if r.Get("age") != interp.Number(72) || r.Get("tags") != (interp.Empty{}) || r.Get("note") != interp.Text("$1 off") {
		t.Errorf("row = %s", interp.FormatText(r))
	}
	if _, err := db.SQL(ctx, "select nope from bg_people", nil); err == nil {
		t.Error("bad SQL should fail")
	}
}

// A table no one has changed follows new sample data; once people save or
// delete a record, new sample data leaves it alone, across reopening too.
func TestSeedRefresh(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.db")
	bg := storetest.People()
	db := open(t, path)
	if _, err := db.List(ctx, bg, nil); err != nil {
		t.Fatal(err)
	}
	newer := storetest.People()
	newer.Seed = []map[string]any{{"id": 10, "name": "Hedy"}, {"id": 11, "name": "Katherine"}}
	l, err := db.List(ctx, newer, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := storetest.Names(l); got != "Hedy,Katherine" {
		t.Errorf("untouched table after new sample data: %s", got)
	}

	// People change it; the sample data changes again; their data stays.
	r, _ := db.Get(ctx, newer, interp.Number(10))
	r.Set("name", interp.Text("Hedy Lamarr"))
	if _, err := db.Put(ctx, newer, r); err != nil {
		t.Fatal(err)
	}
	db.Close()
	db = open(t, path)
	again := storetest.People()
	again.Seed = []map[string]any{{"id": 20, "name": "Radia"}}
	l, err = db.List(ctx, again, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := storetest.Names(l); got != "Hedy Lamarr,Katherine" {
		t.Errorf("touched table after new sample data: %s", got)
	}

	// A delete counts as a change too.
	other := &stack.Background{ID: "pets", Source: "db", Key: "id", Fields: []*stack.Field{{Name: "id", Type: stack.Number}, {Name: "name", Type: stack.Text}},
		Seed: []map[string]any{{"id": 1, "name": "Rex"}, {"id": 2, "name": "Tom"}}}
	if _, err := db.List(ctx, other, nil); err != nil {
		t.Fatal(err)
	}
	if err := db.Delete(ctx, other, interp.Number(2)); err != nil {
		t.Fatal(err)
	}
	other.Seed = []map[string]any{{"id": 3, "name": "Felix"}}
	if l, _ := db.List(ctx, other, nil); storetest.Names(l) != "Rex" {
		t.Errorf("after a delete and new sample data: %s", storetest.Names(l))
	}
}
