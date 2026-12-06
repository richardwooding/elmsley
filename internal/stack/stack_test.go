package stack

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const example = "../../examples/refunds"

func TestLoadExample(t *testing.T) {
	s, err := Load(example)
	if err != nil {
		t.Fatal(err)
	}
	if s.Name != "Refunds" || s.Start != "dashboard" || s.Sources["payments"].Kind != REST {
		t.Errorf("stack = %+v", s)
	}
	if s.Script != nil {
		t.Errorf("unexpected stack script")
	}

	if len(s.Backgrounds) != 2 || s.Backgrounds[0].ID != "refund-request" || s.Backgrounds[1].ID != "summary" {
		t.Fatalf("backgrounds = %v", ids(s.Backgrounds))
	}
	rr := s.Background("refund-request")
	if !rr.IsBound() || rr.Key != "id" || rr.Field("status").Enum[1] != "approved" {
		t.Errorf("refund-request = %+v", rr)
	}
	if rr.Script == nil || !strings.Contains(string(rr.Script.Source), "on openCard") {
		t.Errorf("background script not loaded")
	}
	if rr.Script.Path != filepath.Join("backgrounds", "refund-request", "background.pat") {
		t.Errorf("script path = %q", rr.Script.Path)
	}
	var reject *Part
	for _, p := range rr.Parts {
		if p.ID == "reject" {
			reject = p
		}
	}
	if reject == nil || reject.Script == nil || !strings.Contains(string(reject.Script.Source), "rejected") {
		t.Errorf("part script not attached")
	}
	if s.Background("summary").IsBound() {
		t.Error("summary should be unbound")
	}

	if len(rr.Seed) != 4 || rr.Seed[1]["amount"] != 640 {
		t.Errorf("seed = %v", rr.Seed)
	}

	d := s.Card("dashboard")
	if d == nil || d.Background != "summary" || d.Values["title"] != "Refunds awaiting review" || d.Script == nil {
		t.Errorf("dashboard = %+v", d)
	}
	if s.Card("nope") != nil || s.Background("nope") != nil {
		t.Error("lookup of missing IDs should return nil")
	}
}

func ids(bs []*Background) []string {
	var out []string
	for _, b := range bs {
		out = append(out, b.ID)
	}
	return out
}

func TestRoundTrip(t *testing.T) {
	s, err := Load(example)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := Save(s, dir); err != nil {
		t.Fatal(err)
	}
	s2, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	s.Dir, s2.Dir = "", ""
	if !reflect.DeepEqual(s, s2) {
		t.Errorf("stack changed after save and reload")
	}

	// Saving again produces identical files.
	dir2 := t.TempDir()
	if err := Save(s2, dir2); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"stack.yaml", "backgrounds/refund-request/background.yaml", "cards/dashboard/card.yaml", "seed/refund-request.yaml"} {
		a, _ := os.ReadFile(filepath.Join(dir, rel))
		b, _ := os.ReadFile(filepath.Join(dir2, rel))
		if string(a) != string(b) {
			t.Errorf("%s differs between saves", rel)
		}
	}
	got, _ := os.ReadFile(filepath.Join(dir, "stack.yaml"))
	want := "name: Refunds\ndescription: Approve and track customer refunds.\nstart: dashboard\nsources:\n  billing-db:\n    kind: postgres\n  payments:\n    kind: rest\nmcp:\n  records: write\n  actions:\n    - approve\n    - reject\n"
	if string(got) != want {
		t.Errorf("stack.yaml =\n%s\nwant\n%s", got, want)
	}
}

func TestSaveKeepsFormatting(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(example)); err != nil {
		t.Fatal(err)
	}
	card := filepath.Join(dir, "cards/dashboard/card.yaml")
	orig, _ := os.ReadFile(card)
	commented := "# The first card.\n" + strings.Replace(string(orig), "    label: Pending refunds\n", "    label: Pending refunds # shown above the table\n", 1)
	commented = strings.Replace(commented, "  - id: pending-amounts\n", "\n  # A chart of the same rows.\n  - id: pending-amounts\n", 1)
	os.WriteFile(card, []byte(commented), 0o644)
	files := func() map[string]string {
		out := map[string]string{}
		filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				data, _ := os.ReadFile(path)
				rel, _ := filepath.Rel(dir, path)
				out[rel] = string(data)
			}
			return err
		})
		return out
	}
	before := files()

	// Saving an unchanged stack touches nothing, however its files are laid out.
	s, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := Save(s, dir); err != nil {
		t.Fatal(err)
	}
	if after := files(); !reflect.DeepEqual(before, after) {
		for rel := range before {
			if before[rel] != after[rel] {
				t.Errorf("%s changed:\n%s", rel, after[rel])
			}
		}
	}

	// A change rewrites only its own file, and only what changed in it.
	s.Card("dashboard").Parts[0].Row = 3
	if err := Save(s, dir); err != nil {
		t.Fatal(err)
	}
	after := files()
	for rel := range before {
		if rel != "cards/dashboard/card.yaml" && before[rel] != after[rel] {
			t.Errorf("%s changed", rel)
		}
	}
	got := after["cards/dashboard/card.yaml"]
	want := strings.Replace(commented, "    row: 2\n", "    row: 3\n", 1)
	if got != want {
		t.Errorf("card.yaml =\n%s\nwant\n%s", got, want)
	}
}

func TestSaveNewSeed(t *testing.T) {
	s, err := Load(example)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := Save(s, dir); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(filepath.Join(dir, "seed/refund-request.yaml"))
	first := strings.SplitN(string(got), "- id: 2", 2)[0]
	if want := "- id: 1\n  customerId: 101\n  customerEmail: ada@example.com\n  orderId: 5001\n  amount: 120\n"; !strings.HasPrefix(first, want) || !strings.Contains(first, "createdAt: 2026-11-20\n") {
		t.Errorf("seed starts:\n%s", first)
	}
}

// writeStack creates a stack directory from relative paths to contents.
func writeStack(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for rel, content := range files {
		path := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// mcpStack is a stack with a bound background b, an unbound background u
// and a card c, each with a button "go", plus extra stack.yaml lines.
func mcpStack(extra string) map[string]string {
	button := "  - id: go\n    kind: button\n    label: Go\n    row: 1\n"
	return map[string]string{
		"stack.yaml": "name: S\nsources:\n  db:\n    kind: postgres\n" + extra,
		"backgrounds/b/background.yaml": "name: B\nsource: db\ntable: t\nkey: id\nfields:\n  - name: id\n    type: number\nparts:\n" + button +
			"  - id: title\n    kind: field\n    label: Title\n    row: 2\n",
		"backgrounds/u/background.yaml": "name: U\nparts:\n" + button,
		"cards/c/card.yaml":             "name: C\nparts:\n" + button,
	}
}

func TestValidation(t *testing.T) {
	const stackYAML = "name: S\nsources:\n  db:\n    kind: postgres\n  api:\n    kind: rest\n"
	bg := func(body string) map[string]string {
		return map[string]string{"stack.yaml": stackYAML, "backgrounds/b/background.yaml": body}
	}
	withCard := func(bgBody, cardBody string) map[string]string {
		m := bg(bgBody)
		m["cards/c/card.yaml"] = cardBody
		return m
	}
	const plainBG = "name: B\nfields:\n  - name: title\n    type: text\n  - name: n\n    type: number\nparts:\n  - id: save\n    kind: button\n    label: Save\n    row: 1\n"

	tests := []struct {
		name  string
		files map[string]string
		want  string // "file: message" suffix of one error
	}{
		{"missing stack.yaml", map[string]string{}, "stack.yaml: missing"},
		{"name required", map[string]string{"stack.yaml": "description: x\n"}, "stack.yaml: name is required"},
		{"unknown key", map[string]string{"stack.yaml": "name: S\ncolour: red\n"}, "stack.yaml: line 2: field colour not found"},
		{"yaml syntax", map[string]string{"stack.yaml": "name: [\n"}, "stack.yaml: line 1: did not find expected node content"},
		{"wrong yaml type", map[string]string{"stack.yaml": "name: [a]\n"}, "cannot unmarshal !!seq into string"},
		{"bad source kind", map[string]string{"stack.yaml": "name: S\nsources:\n  db:\n    kind: mysql\n"}, `source "db": kind must be sqlite, postgres or rest`},
		{"bad source name", map[string]string{"stack.yaml": "name: S\nsources:\n  My_DB:\n    kind: rest\n"}, `source "My_DB": names must be lower-case kebab-case`},
		{"bad start", map[string]string{"stack.yaml": "name: S\nstart: nowhere\n"}, `start "nowhere" is not a card or background`},
		{"bad mcp records", map[string]string{"stack.yaml": "name: S\nmcp:\n  records: all\n"}, `stack.yaml: mcp: records must be none, read or write, not "all"`},
		{"bad theme accent", map[string]string{"stack.yaml": "name: S\ntheme:\n  accent: teal\n"}, `stack.yaml: theme: accent must be a colour written #rrggbb, like #2f7d6d, not "teal"`},
		{"bad theme mode", map[string]string{"stack.yaml": "name: S\ntheme:\n  mode: dim\n"}, `stack.yaml: theme: mode must be system, light or dark, not "dim"`},
		{"unknown mcp key", map[string]string{"stack.yaml": "name: S\nmcp:\n  tools: all\n"}, "stack.yaml: line 3: field tools not found"},
		{"mcp action names nothing", mcpStack("mcp:\n  actions: [nope]\n"), `stack.yaml: mcp: action "nope" names no part`},
		{"mcp action ambiguous", mcpStack("mcp:\n  actions: [go]\n"), `stack.yaml: mcp: action "go" is ambiguous; write one of b/go, u/go, c/go`},
		{"mcp action not a button", mcpStack("mcp:\n  actions: [b/title]\n"), `stack.yaml: mcp: action "b/title" is a field, not a button`},
		{"mcp action twice", mcpStack("mcp:\n  actions: [b/go, b/go]\n"), `stack.yaml: mcp: action "b/go" is listed twice`},

		{"missing background.yaml", map[string]string{"stack.yaml": "name: S\n", "backgrounds/b/notes.txt": "x"}, "backgrounds/b/background.yaml: missing"},
		{"bad background ID", map[string]string{"stack.yaml": "name: S\n", "backgrounds/Big_One/background.yaml": "name: B\n"}, `background ID "Big_One" must be lower-case kebab-case`},
		{"background name required", bg("fields: []\n"), "background.yaml: name is required"},
		{"unknown source", bg("name: B\nsource: nope\nkey: id\nfields:\n  - name: id\n    type: number\n"), `source "nope" is not defined in stack.yaml`},
		{"postgres needs table", bg("name: B\nsource: db\nkey: id\nfields:\n  - name: id\n    type: number\n"), `table is required for postgres source "db"`},
		{"rest needs path", bg("name: B\nsource: api\nkey: id\nfields:\n  - name: id\n    type: number\n"), `path is required for rest source "api"`},
		{"rest on postgres", bg("name: B\nsource: db\ntable: t\nrest: {paging: link}\nkey: id\nfields:\n  - name: id\n    type: number\n"), "rest settings are only for rest sources"},
		{"rest unbound", bg("name: B\nrest: {paging: link}\n"), "rest needs a source"},
		{"bad paging", bg("name: B\nsource: api\npath: /x\nrest: {paging: pages}\nkey: id\nfields:\n  - name: id\n    type: number\n"), "rest paging must be one of none, link, cursor, page"},
		{"cursor without cursor", bg("name: B\nsource: api\npath: /x\nrest: {paging: cursor}\nkey: id\nfields:\n  - name: id\n    type: number\n"), "rest paging cursor needs cursor"},
		{"page size on link paging", bg("name: B\nsource: api\npath: /x\nrest: {paging: link, page_size: 50}\nkey: id\nfields:\n  - name: id\n    type: number\n"), "rest page_size is only for paging page"},
		{"filter not a field", bg("name: B\nsource: api\npath: /x\nrest: {filters: [status]}\nkey: id\nfields:\n  - name: id\n    type: number\n"), `rest filter "status" is not a field`},
		{"path on postgres", bg("name: B\nsource: db\ntable: t\npath: /x\nkey: id\nfields:\n  - name: id\n    type: number\n"), "path is only for rest sources"},
		{"table on rest", bg("name: B\nsource: api\npath: /x\ntable: t\nkey: id\nfields:\n  - name: id\n    type: number\n"), "table is only for postgres and sqlite sources"},
		{"key required", bg("name: B\nsource: db\ntable: t\n"), "key is required for a bound background"},
		{"key must be field", bg("name: B\nsource: db\ntable: t\nkey: id\n"), `key "id" is not a field`},
		{"unbound with table", bg("name: B\ntable: t\n"), "table needs a source"},
		{"unbound with key", bg("name: B\nkey: id\n"), "key needs a source"},
		{"bad field name", bg("name: B\nfields:\n  - name: two words\n    type: text\n"), `field "two words": names must be identifiers`},
		{"duplicate field", bg("name: B\nfields:\n  - name: a\n    type: text\n  - name: a\n    type: text\n"), `field "a" is defined twice`},
		{"bad field type", bg("name: B\nfields:\n  - name: a\n    type: string\n"), `field "a": type must be text, number, boolean or date`},
		{"enum on number", bg("name: B\nfields:\n  - name: a\n    type: number\n    enum: [x]\n"), "enum is only for text fields"},
		{"multiline on date", bg("name: B\nfields:\n  - name: a\n    type: date\n    multiline: true\n"), "multiline is only for text fields"},
		{"negative columns", bg("name: B\nlayout:\n  columns: -1\n"), "layout columns must be positive"},

		{"bad part kind", bg("name: B\nparts:\n  - id: x\n    kind: slider\n    row: 1\n"), `part "x": kind must be one of`},
		{"bad chart type", bg("name: B\nparts:\n  - id: c\n    kind: chart\n    row: 1\n    props: {type: pie}\n"), `part "c": chart type must be bar or line`},
		{"chart axis not text", bg("name: B\nparts:\n  - id: c\n    kind: chart\n    row: 1\n    props: {x: 3}\n"), `part "c": x must be text`},
		{"image asset missing", bg("name: B\nparts:\n  - id: i\n    kind: image\n    row: 1\n    props: {src: assets/ship.png}\n"), `part "i": src "assets/ship.png" is not a file in the stack's assets/`},
		{"image src http", bg("name: B\nparts:\n  - id: i\n    kind: image\n    row: 1\n    props: {src: \"http://example.com/a.png\"}\n"), `part "i": src must be a file in assets/, like assets/ship.png (png, jpg, gif, webp or svg), or start with https://`},
		{"image bad fit", bg("name: B\nparts:\n  - id: i\n    kind: image\n    row: 1\n    props: {fit: stretch}\n"), `part "i": image fit must be contain or cover`},
		{"image alt not text", bg("name: B\nparts:\n  - id: i\n    kind: image\n    row: 1\n    props: {alt: 3}\n"), `part "i": alt must be text`},
		{"bad button tone", bg("name: B\nparts:\n  - id: b\n    kind: button\n    row: 1\n    props: {tone: loud}\n"), `part "b": button tone must be default, primary or danger`},
		{"bad text tone", bg("name: B\nparts:\n  - id: t\n    kind: text\n    row: 1\n    props: {tone: primary}\n"), `part "t": text tone must be default, info, success, warning or danger`},
		{"chart y list too long", bg("name: B\nparts:\n  - id: c\n    kind: chart\n    row: 1\n    props: {y: [a, b, c, d, e, f, g, h, i]}\n"), `part "c": y lists 1 to 8 fields, not 9`},
		{"chart y not text", bg("name: B\nparts:\n  - id: c\n    kind: chart\n    row: 1\n    props: {y: 3}\n"), `part "c": y must be a field name or a list of them`},
		{"bad text style", bg("name: B\nparts:\n  - id: t\n    kind: text\n    row: 1\n    props: {style: title}\n"), `part "t": text style must be body, heading or note`},
		{"bad text align", bg("name: B\nparts:\n  - id: t\n    kind: text\n    row: 1\n    props: {align: middle}\n"), `part "t": text align must be left, center or right`},
		{"embed not http", bg("name: B\nparts:\n  - id: e\n    kind: embed\n    row: 1\n    props: {url: \"javascript:alert(1)\"}\n"), `part "e": url must start with http:// or https://`},
		{"bad part ID", bg("name: B\nparts:\n  - id: Save\n    kind: button\n    row: 1\n"), `part ID "Save" must be lower-case kebab-case`},
		{"bind on button", bg("name: B\nfields:\n  - name: a\n    type: text\nparts:\n  - id: x\n    kind: button\n    bind: a\n    row: 1\n"), `part "x": only field parts can bind`},
		{"bind to unknown field", bg("name: B\nparts:\n  - id: x\n    kind: field\n    bind: nope\n    row: 1\n"), `part "x": bind "nope" is not a field of the background`},
		{"row required", bg("name: B\nparts:\n  - id: x\n    kind: button\n"), `part "x": row must be 1 or more`},
		{"negative span", bg("name: B\nparts:\n  - id: x\n    kind: button\n    row: 1\n    span: -2\n"), "col, span and height must be positive"},
		{"outside grid", bg("name: B\nlayout:\n  columns: 6\nparts:\n  - id: x\n    kind: button\n    row: 1\n    col: 5\n    span: 3\n"), "columns 5–7 fall outside the 6-column grid"},
		{"duplicate part ID", bg("name: B\nparts:\n  - id: x\n    kind: button\n    row: 1\n  - id: x\n    kind: field\n    row: 2\n"), `part ID "x" is used twice`},
		{"duplicate label same kind", bg("name: B\nparts:\n  - id: a\n    kind: button\n    label: Go\n    row: 1\n  - id: b\n    kind: button\n    label: Go\n    row: 2\n"), `two button parts are labelled "Go"`},
		{"script for unknown part", func() map[string]string {
			m := bg(plainBG)
			m["backgrounds/b/parts/nope.pat"] = "on click\nend click\n"
			return m
		}(), `parts/nope.pat: script for unknown part "nope"`},

		{"seed unknown background", map[string]string{"stack.yaml": "name: S\n", "seed/x.yaml": "- a: 1\n"}, `seed/x.yaml: seed data for unknown background "x"`},
		{"seed on unbound background", func() map[string]string {
			m := bg(plainBG)
			m["seed/b.yaml"] = "- title: x\n"
			return m
		}(), "seed/b.yaml: seed data is only for backgrounds bound to a data source"},
		{"seed unknown field", func() map[string]string {
			m := bg("name: B\nsource: db\ntable: t\nkey: id\nfields:\n  - name: id\n    type: number\n")
			m["seed/b.yaml"] = "- id: 1\n  nope: 2\n"
			return m
		}(), `record 1: b has no field "nope"`},
		{"seed wrong type", func() map[string]string {
			m := bg("name: B\nsource: db\ntable: t\nkey: id\nfields:\n  - name: id\n    type: number\n")
			m["seed/b.yaml"] = "- id: one\n"
			return m
		}(), "record 1: id must be number"},
		{"seed missing key", func() map[string]string {
			m := bg("name: B\nsource: db\ntable: t\nkey: id\nfields:\n  - name: id\n    type: number\n  - name: n\n    type: text\n")
			m["seed/b.yaml"] = "- n: x\n"
			return m
		}(), "record 1: key id is missing"},
		{"seed duplicate key", func() map[string]string {
			m := bg("name: B\nsource: db\ntable: t\nkey: id\nfields:\n  - name: id\n    type: number\n")
			m["seed/b.yaml"] = "- id: 1\n- id: 1\n"
			return m
		}(), "record 2: key id 1 is used twice"},
		{"seed not a list", func() map[string]string {
			m := bg("name: B\nsource: db\ntable: t\nkey: id\nfields:\n  - name: id\n    type: number\n")
			m["seed/b.yaml"] = "id: 1\n"
			return m
		}(), "cannot unmarshal !!map into []map[string]interface {}"},

		{"email bad name", map[string]string{"stack.yaml": stackYAML, "emails/Late_Notice.yaml": "subject: s\nbody: b\n"}, `emails/Late_Notice.yaml: email template name "Late_Notice" must be lower-case kebab-case`},
		{"email needs subject", map[string]string{"stack.yaml": stackYAML, "emails/late.yaml": "body: b\n"}, "emails/late.yaml: subject is required"},
		{"email needs body", map[string]string{"stack.yaml": stackYAML, "emails/late.yaml": "subject: s\n"}, "emails/late.yaml: body is required"},
		{"email unknown key", map[string]string{"stack.yaml": stackYAML, "emails/late.yaml": "subject: s\nbody: b\nhtml: x\n"}, "emails/late.yaml: line 3: field html not found"},
		{"email unclosed placeholder", map[string]string{"stack.yaml": stackYAML, "emails/late.yaml": "subject: \"{{name\"\nbody: b\n"}, "emails/late.yaml: subject: a {{ has no closing }}"},
		{"email bad placeholder", map[string]string{"stack.yaml": stackYAML, "emails/late.yaml": "subject: s\nbody: \"{{1 + 2}}\"\n"}, "emails/late.yaml: body: {{1 + 2}} is not a field name"},
		{"email unknown background", map[string]string{"stack.yaml": stackYAML, "emails/late.yaml": "background: nope\nsubject: s\nbody: b\n"}, `emails/late.yaml: background "nope" does not exist`},
		{"email field not in background", func() map[string]string {
			m := bg(plainBG)
			m["emails/late.yaml"] = "background: b\nsubject: \"{{title}}\"\nbody: \"{{ titel.x }}\"\n"
			return m
		}(), `emails/late.yaml: body: {{titel.x}}: background b has no field "titel"`},

		{"card name required", withCard(plainBG, "background: b\n"), "card.yaml: name is required"},
		{"card unknown background", withCard(plainBG, "name: C\nbackground: zz\n"), `background "zz" does not exist`},
		{"card on bound background", withCard("name: B\nsource: db\ntable: t\nkey: id\nfields:\n  - name: id\n    type: number\n", "name: C\nbackground: b\n"), "is bound to a data source"},
		{"card part ID clashes with background", withCard(plainBG, "name: C\nbackground: b\nparts:\n  - id: save\n    kind: field\n    row: 2\n"), `part ID "save" is used twice`},
		{"card label clashes with background", withCard(plainBG, "name: C\nbackground: b\nparts:\n  - id: other\n    kind: button\n    label: Save\n    row: 2\n"), `two button parts are labelled "Save"`},
		{"card bind uses background fields", withCard(plainBG, "name: C\nbackground: b\nparts:\n  - id: t\n    kind: field\n    bind: nope\n    row: 2\n"), `bind "nope" is not a field`},
		{"values without background", withCard(plainBG, "name: C\nvalues:\n  title: x\n"), "values need a background with fields"},
		{"value for unknown field", withCard(plainBG, "name: C\nbackground: b\nvalues:\n  nope: x\n"), `value for "nope": background "b" has no such field`},
		{"value wrong type", withCard(plainBG, "name: C\nbackground: b\nvalues:\n  n: ten\n"), `value for "n" must be number`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := writeStack(t, tt.files)
			_, err := Load(dir)
			var errs Errors
			if !errors.As(err, &errs) {
				t.Fatalf("got %v, want stack.Errors", err)
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("errors:\n%v\nwant one containing %q", err, tt.want)
			}
			if strings.Contains(tt.name, "yaml") && len(errs) != 1 {
				t.Errorf("a YAML error should be reported alone, got:\n%v", err)
			}
			// Every error names a file inside the stack.
			for _, e := range errs {
				if !strings.HasPrefix(e.File, dir) {
					t.Errorf("error file %q not under %q", e.File, dir)
				}
			}
		})
	}
}

func TestValidValues(t *testing.T) {
	dir := writeStack(t, map[string]string{
		"stack.yaml": "name: S\n",
		"backgrounds/b/background.yaml": "name: B\nfields:\n  - name: t\n    type: text\n  - name: n\n    type: number\n" +
			"  - name: f\n    type: number\n  - name: ok\n    type: boolean\n  - name: d\n    type: date\n  - name: ts\n    type: date\n",
		"cards/c/card.yaml": "name: C\nbackground: b\nvalues:\n  t: hi\n  n: 3\n  f: 2.5\n  ok: true\n  d: 2026-11-27\n  ts: \"2026-11-27T10:00:00Z\"\n",
	})
	if _, err := Load(dir); err != nil {
		t.Fatal(err)
	}
}

func TestLoadNotADirectory(t *testing.T) {
	if _, err := Load(filepath.Join(t.TempDir(), "missing")); err == nil || errors.As(err, new(Errors)) {
		t.Errorf("missing dir: got %v, want plain error", err)
	}
	file := filepath.Join(t.TempDir(), "f")
	os.WriteFile(file, nil, 0o644)
	if _, err := Load(file); err == nil || !strings.Contains(err.Error(), "is not a directory") {
		t.Errorf("file: got %v", err)
	}
}

func TestChain(t *testing.T) {
	dir := writeStack(t, map[string]string{
		"stack.yaml":                    "name: S\n",
		"stack.pat":                     "-- stack\n",
		"backgrounds/b/background.yaml": "name: B\nparts:\n  - id: bp\n    kind: button\n    row: 1\n",
		"backgrounds/b/background.pat":  "-- bg\n",
		"backgrounds/b/parts/bp.pat":    "-- bg part\n",
		"cards/c/card.yaml":             "name: C\nbackground: b\nparts:\n  - id: cp\n    kind: button\n    row: 2\n",
		"cards/c/card.pat":              "-- card\n",
		"cards/c/parts/cp.pat":          "-- card part\n",
		"cards/plain/card.yaml":         "name: Plain\n",
	})
	s, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	names := func(chain []*Script) string {
		var out []string
		for _, sc := range chain {
			out = append(out, strings.TrimSpace(strings.TrimPrefix(string(sc.Source), "--")))
		}
		return strings.Join(out, " > ")
	}
	tests := []struct {
		bg, card, part, want string
	}{
		{"", "c", "cp", "card part > card > bg > stack"},
		{"", "c", "bp", "bg part > card > bg > stack"}, // background part seen on card c
		{"", "c", "", "card > bg > stack"},
		{"b", "", "bp", "bg part > bg > stack"},
		{"b", "", "", "bg > stack"},
		{"", "plain", "", "stack"},
		{"", "", "", "stack"},
		{"", "c", "missing", "card > bg > stack"},
	}
	for _, tt := range tests {
		if got := names(s.Chain(tt.bg, tt.card, tt.part)); got != tt.want {
			t.Errorf("Chain(%q, %q, %q) = %s, want %s", tt.bg, tt.card, tt.part, got, tt.want)
		}
	}
}

// Buttons on a bound background, on an unbound (shared) background, and on
// a card can all be actions (issue #32).
func TestMCPActions(t *testing.T) {
	s, err := Load(writeStack(t, mcpStack("mcp:\n  actions: [b/go, u/go, c/go]\n")))
	if err != nil {
		t.Fatal(err)
	}
	var owners []string
	for _, a := range s.MCPActions() {
		owners = append(owners, a.Owner())
	}
	if got := strings.Join(owners, " "); got != "b u c" {
		t.Errorf("owners = %s", got)
	}
}

// Email templates load, save, and are removed with the stack's other files
// (issue #20).
func TestEmails(t *testing.T) {
	dir := writeStack(t, map[string]string{
		"stack.yaml":         "name: S\n",
		"emails/late.yaml":   "# Sent by the Remind button.\nsubject: \"{{item}} is late\"\nbody: |\n  Hi {{borrower}},\n\n  Please bring it back.\n",
		"emails/thanks.yaml": "subject: Thanks\nbody: Thank you.\n",
		"emails/notes.txt":   "not a template",
	})
	s, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Emails) != 2 || s.Email("late").Body != "Hi {{borrower}},\n\nPlease bring it back.\n" || s.Email("nope") != nil {
		t.Fatalf("emails = %+v", s.Emails)
	}
	_, names, err := Fill(s.Email("late").Subject+s.Email("late").Body, nil)
	if err != nil || strings.Join(names, ",") != "item,borrower" {
		t.Errorf("placeholders = %v, %v", names, err)
	}

	// A change keeps the comment (a changed value is quoted as YAML writes
	// it); a removed template's file goes.
	s.Email("late").Subject = "{{item}} is overdue"
	s.Emails = s.Emails[:1]
	if err := Save(s, dir); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(dir, "emails/late.yaml"))
	if got := string(data); got != "# Sent by the Remind button.\nsubject: '{{item}} is overdue'\nbody: |\n  Hi {{borrower}},\n\n  Please bring it back.\n" {
		t.Errorf("late.yaml:\n%s", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "emails/thanks.yaml")); !os.IsNotExist(err) {
		t.Errorf("thanks.yaml should be gone: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "emails/notes.txt")); err != nil {
		t.Errorf("notes.txt should stay: %v", err)
	}
}

// A stack's assets/ holds its pictures; image parts name them (issue #40).
func TestAssets(t *testing.T) {
	dir := writeStack(t, map[string]string{
		"stack.yaml":             "name: S\n",
		"assets/ship.svg":        "<svg xmlns='http://www.w3.org/2000/svg'/>",
		"assets/photos/dock.JPG": "jpg",
		"assets/notes.txt":       "not served",
		"assets/.hidden.png":     "dotfile",
		"cards/c/card.yaml":      "name: C\nparts:\n  - id: pic\n    kind: image\n    row: 1\n    props: {src: assets/photos/dock.JPG, alt: The dock, fit: cover}\n  - id: web\n    kind: image\n    row: 2\n    props: {src: \"https://example.com/a.png\"}\n",
	})
	s, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(s.Assets, " "); got != "assets/photos/dock.JPG assets/ship.svg" {
		t.Errorf("assets = %s", got)
	}
	f, err := s.OpenAsset("photos/dock.JPG")
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	for _, name := range []string{"../stack.yaml", "notes.txt", "/etc/passwd.png", "nope.png", "../cards/c/card.yaml"} {
		if f, err := s.OpenAsset(name); err == nil {
			f.Close()
			t.Errorf("OpenAsset(%q) should fail", name)
		}
	}
	// Saving leaves assets alone.
	if err := Save(s, dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "assets/notes.txt")); err != nil {
		t.Errorf("notes.txt: %v", err)
	}
}

// Audio and video parts name assets of their own kind (issue #54).
func TestMediaParts(t *testing.T) {
	files := func(card string) map[string]string {
		return map[string]string{
			"stack.yaml":        "name: S\n",
			"assets/theme.mp3":  "ID3",
			"assets/intro.mp4":  "mp4",
			"assets/intro.vtt":  "WEBVTT",
			"assets/poster.png": "png",
			"cards/c/card.yaml": "name: C\nparts:\n" + card,
		}
	}
	ok := "  - id: a\n    kind: audio\n    row: 1\n    props: {src: assets/theme.mp3}\n" +
		"  - id: v\n    kind: video\n    row: 2\n    props: {src: assets/intro.mp4, poster: assets/poster.png, captions: assets/intro.vtt}\n" +
		"  - id: w\n    kind: video\n    row: 3\n    props: {src: \"https://example.com/talk.webm\"}\n"
	if _, err := Load(writeStack(t, files(ok))); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct{ part, want string }{
		{"  - id: a\n    kind: audio\n    row: 1\n    props: {src: assets/intro.mp4}\n", `part "a": src must be assets/theme.mp3 (mp3, m4a, ogg or wav), not assets/intro.mp4`},
		{"  - id: v\n    kind: video\n    row: 1\n    props: {poster: assets/theme.mp3}\n", `part "v": poster must be assets/ship.png (png, jpg, gif, webp or svg), not assets/theme.mp3`},
		{"  - id: v\n    kind: video\n    row: 1\n    props: {captions: \"https://example.com/c.vtt\"}\n", `part "v": captions must be a file in assets/, like assets/intro.vtt (WebVTT)`},
		{"  - id: v\n    kind: video\n    row: 1\n    props: {src: \"http://example.com/a.mp4\"}\n", `part "v": src must be a file in assets/, like assets/intro.mp4 (mp4 or webm), or start with https://`},
	} {
		_, err := Load(writeStack(t, files(tt.part)))
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("got %v\nwant %s", err, tt.want)
		}
	}
}

// A sqlite source needs no table name (its table is then bg_<id>), and may
// have one, as Postgres will need; path stays REST's.
func TestSQLiteSource(t *testing.T) {
	const stackYAML = "name: S\nsources:\n  local:\n    kind: sqlite\n"
	fields := "key: id\nfields:\n  - name: id\n    type: number\n"
	for _, tc := range []struct{ name, bg, want string }{
		{"no table", "name: B\nsource: local\n" + fields, ""},
		{"a table", "name: B\nsource: local\ntable: books\n" + fields, ""},
		{"a path", "name: B\nsource: local\npath: /books\n" + fields, "path is only for rest sources"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Load(writeStack(t, map[string]string{"stack.yaml": stackYAML, "backgrounds/b/background.yaml": tc.bg}))
			if tc.want == "" && err != nil {
				t.Fatal(err)
			}
			if tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
}

// A card written with an empty one-line list (parts: []) gets its new parts
// in block style, while lists written on one line with content keep that
// style.
func TestSaveFillsEmptyFlowListInBlockStyle(t *testing.T) {
	dir := writeStack(t, map[string]string{
		"stack.yaml":           "name: S\nstart: home\n",
		"cards/home/card.yaml": "name: Home\nparts: []\n",
	})
	s, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	c := s.Card("home")
	c.Parts = append(c.Parts,
		&Part{ID: "title", Kind: "text", Label: "Recipes", Row: 1, Span: 12},
		&Part{ID: "list", Kind: "table", Label: "All", Row: 2, Span: 12, Props: map[string]any{"columns": []any{"name", "cuisine"}}},
	)
	if err := Save(s, dir); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(filepath.Join(dir, "cards/home/card.yaml"))
	if strings.Contains(string(got), "parts: [") || !strings.Contains(string(got), "parts:\n  - id: title\n") {
		t.Errorf("card.yaml:\n%s", got)
	}

	// A one-line list that already had content stays on one line.
	os.WriteFile(filepath.Join(dir, "cards/home/card.yaml"), []byte("name: Home\nparts:\n  - id: list\n    kind: table\n    label: All\n    row: 1\n    span: 12\n    props:\n      columns: [name, cuisine]\n"), 0o644)
	s, err = Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	s.Card("home").Parts[0].Label = "Every recipe"
	if err := Save(s, dir); err != nil {
		t.Fatal(err)
	}
	got, _ = os.ReadFile(filepath.Join(dir, "cards/home/card.yaml"))
	if !strings.Contains(string(got), "columns: [name, cuisine]") || !strings.Contains(string(got), "label: Every recipe") {
		t.Errorf("card.yaml:\n%s", got)
	}
}
