package stackcheck

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/richardwooding/elmsley/internal/stack"
)

const example = "../../examples/refunds"

// TestExamplesAreClean checks every example stack.
func TestExamplesAreClean(t *testing.T) {
	stacks, _ := filepath.Glob("../../examples/*/stack.yaml")
	if len(stacks) < 2 {
		t.Fatalf("found %d example stacks", len(stacks))
	}
	for _, f := range stacks {
		dir := filepath.Dir(f)
		t.Run(filepath.Base(dir), func(t *testing.T) {
			s, err := stack.Load(dir)
			if err != nil {
				t.Fatal(err)
			}
			if diags := Stack(s); len(diags) > 0 {
				t.Errorf("unexpected diagnostics:\n%v", diags)
			}
		})
	}
}

// copyExample copies the example stack and overwrites the given files.
func copyExample(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	err := filepath.WalkDir(example, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(example, path)
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		dst := filepath.Join(dir, rel)
		os.MkdirAll(filepath.Dir(dst), 0o755)
		return os.WriteFile(dst, data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	for rel, content := range files {
		dst := filepath.Join(dir, rel)
		os.MkdirAll(filepath.Dir(dst), 0o755)
		if err := os.WriteFile(dst, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestContexts(t *testing.T) {
	dir := copyExample(t, map[string]string{
		// A background part sees the background's parts and record.
		"backgrounds/refund-request/parts/reject.pat": `on click
  set r to the current record
  notify r.stauts
  set button "History".visible to false
end click
`,
		// A card sees its own parts and its background's, has no record, and
		// can call functions from its background and the stack.
		"cards/dashboard/card.pat": `on openCard
  set field "Title" to greeting()
  set table "Pending refunds" to stackHelper()
  notify the current record
  notify bgOnly()
end openCard
`,
		"backgrounds/summary/background.pat": `function greeting
  return "hi"
end greeting
`,
		// The stack script knows backgrounds but not parts or the record.
		"stack.pat": `on openStack
  notify the current record.anything
  set x to field "Whatever"
  set rows to query "nope"
end openStack

function stackHelper
  return []
end stackHelper
`,
		// Syntax errors are reported, and that script is otherwise skipped.
		"cards/dashboard/parts/refresh.pat": "on click\n  set x = 1\nend click\n",
	})
	s, err := stack.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, d := range Stack(s) {
		rel, _ := filepath.Rel(dir, d.File)
		got = append(got, rel+":"+d.Pos.String()+": "+d.Severity.String()+": "+d.Msg)
	}
	want := []string{
		`backgrounds/refund-request/parts/reject.pat:3:12: error: refund-request has no field "stauts"; did you mean status?`,
		`backgrounds/refund-request/parts/reject.pat:4:7: error: no button "History" on this card or background`,
		"cards/dashboard/card.pat:4:10: error: there is no current record here; only scripts on a background bound to a data source have one",
		`cards/dashboard/card.pat:5:10: error: unknown function "bgOnly"`,
		"cards/dashboard/parts/refresh.pat:2:9: error: unexpected '='; use `set x to …` to assign and `is` to compare",
		`stack.pat:4:21: error: no background "nope" in this stack`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("\ngot:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
	if !strings.HasPrefix(Stack(s)[0].String(), filepath.Join(dir, "backgrounds")) {
		t.Errorf("String() should start with the file path: %s", Stack(s)[0])
	}
}
