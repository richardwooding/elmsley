package edit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/richardwooding/elmsley/internal/runtime"
)

// Backgrounds and their sample records, as the AI builds a records model.
func TestBackgroundsAndSeeds(t *testing.T) {
	dir := copyExample(t)
	s := load(t, dir)
	rt, _ := runtime.New(s, runtime.NewMemStore(s))
	ed := NewEditor(dir, rt)
	ed.Lock("a", "Ada")
	apply := func(op Op, wantErr string) Outcome {
		t.Helper()
		out, err := ed.Apply("a", op)
		switch {
		case wantErr == "" && err != nil:
			t.Fatalf("%s: %v", Describe(op), err)
		case wantErr != "" && (err == nil || !strings.Contains(err.Error(), wantErr)):
			t.Fatalf("%s: got %v, want an error containing %q", Describe(op), err, wantErr)
		}
		return out
	}
	str := func(v string) *string { return &v }
	field := func(name, typ string) FieldChanges { return FieldChanges{Name: str(name), Type: str(typ)} }
	recipe := Op{Op: "addBackground", BackgroundSet: &BackgroundChanges{Name: str("Recipe"), Source: str("kitchen"), Table: str("recipes"), Key: str("id")},
		Fields: []FieldChanges{field("id", "number"), field("name", "text"), field("minutes", "number"), field("vegetarian", "boolean")}}

	apply(recipe, `source "kitchen" is not defined`)
	apply(Op{Op: "setSource", Name: "kitchen", Kind: "sqlite"}, "")
	if got := Describe(recipe); got != "Add background Recipe (source kitchen, table recipes, 4 fields)" {
		t.Errorf("describe = %q", got)
	}
	out := apply(recipe, "")
	if out.Result.Background != "recipe" {
		t.Errorf("result = %+v", out.Result)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "backgrounds/recipe/background.yaml")); err != nil || !strings.Contains(string(data), "table: recipes") {
		t.Errorf("background.yaml: %s, %v", data, err)
	}
	apply(Op{Op: "addBackground", Background: "recipe", BackgroundSet: &BackgroundChanges{Name: str("Again")}}, `there is already a background "recipe"`)
	apply(Op{Op: "addBackground", BackgroundSet: &BackgroundChanges{Name: str("Pantry"), Source: str("kitchen")}, Fields: []FieldChanges{field("id", "number")}}, "needs a key")
	apply(Op{Op: "addBackground", BackgroundSet: &BackgroundChanges{Name: str("Pantry"), Source: str("kitchen"), Key: str("code")}, Fields: []FieldChanges{field("id", "number")}}, `key "code" is not a field`)
	apply(Op{Op: "addBackground", BackgroundSet: &BackgroundChanges{Name: str(" ")}}, "needs backgroundSet.name")
	tmpl := apply(Op{Op: "addBackground", BackgroundSet: &BackgroundChanges{Name: str("Note page")}, Fields: []FieldChanges{field("body", "text")}}, "")
	if tmpl.Result.Background != "note-page" {
		t.Errorf("an unbound background's ID = %q", tmpl.Result.Background)
	}

	// Sample records.
	seed := Op{Op: "setSeed", Background: "recipe", Records: []map[string]any{
		{"id": 1, "name": "Shakshuka", "minutes": 30, "vegetarian": true},
		{"id": 2, "name": "Carbonara", "minutes": 25, "vegetarian": false},
	}}
	if got := Describe(seed); got != "Set 2 sample records for background recipe" {
		t.Errorf("describe = %q", got)
	}
	apply(seed, "")
	if data, _ := os.ReadFile(filepath.Join(dir, "seed/recipe.yaml")); !strings.Contains(string(data), "name: Shakshuka") {
		t.Errorf("seed/recipe.yaml:\n%s", data)
	}
	apply(Op{Op: "setSeed", Background: "recipe", Records: []map[string]any{{"id": 1, "minutes": "half an hour"}}}, "record 1: minutes must be number")
	apply(Op{Op: "setSeed", Background: "recipe", Records: []map[string]any{{"name": "No key"}}}, "record 1: key id is missing")
	apply(Op{Op: "setSeed", Background: "note-page", Records: []map[string]any{{"body": "x"}}}, "is not bound to a data source")
	many := make([]map[string]any, MaxSeedRecords+1)
	for i := range many {
		many[i] = map[string]any{"id": i}
	}
	apply(Op{Op: "setSeed", Background: "recipe", Records: many}, "at most 500 sample records")

	// Undo puts the sample records back as they were.
	apply(Op{Op: "setSeed", Background: "recipe", Records: []map[string]any{}}, "")
	if _, err := os.Stat(filepath.Join(dir, "seed/recipe.yaml")); err == nil {
		t.Error("an empty list should remove the seed file")
	}
	if _, err := ed.Undo("a"); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "seed/recipe.yaml")); !strings.Contains(string(data), "Carbonara") {
		t.Errorf("after undo:\n%s", data)
	}

	// Deleting: not while cards use a background; the seed goes with it.
	apply(Op{Op: "deleteBackground", Background: "summary"}, "cards dashboard use background summary")
	apply(Op{Op: "deleteBackground", Background: "recipe"}, "")
	for _, f := range []string{"backgrounds/recipe/background.yaml", "seed/recipe.yaml"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err == nil {
			t.Errorf("%s should be gone", f)
		}
	}
	apply(Op{Op: "deleteBackground", Background: "recipe"}, `no background "recipe"`)
}
