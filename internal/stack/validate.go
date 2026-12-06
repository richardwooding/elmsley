package stack

import (
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

var (
	idPattern    = regexp.MustCompile(`^[a-z][a-z0-9]*(-[a-z0-9]+)*$`)
	fieldPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	fieldTypes   = []string{Text, Number, Boolean, Date}
)

type validator struct {
	s    *Stack
	errs Errors
}

// Validate checks a stack held in memory, as Load does after reading it.
// Error paths are relative to s.Dir.
func Validate(s *Stack) Errors { return validate(s) }

var hexColour = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

func validate(s *Stack) Errors {
	v := &validator{s: s}
	v.stack()
	for _, b := range s.Backgrounds {
		v.background(b)
	}
	for _, c := range s.Cards {
		v.card(c)
	}
	for _, e := range s.Emails {
		v.email(e)
	}
	return v.errs
}

// email checks a template: its name, that it has a subject and body, and
// that its placeholders are well formed and, if it names a background,
// fields of that background.
func (v *validator) email(e *Email) {
	file := filepath.Join("emails", e.Name+".yaml")
	if !idPattern.MatchString(e.Name) {
		v.errorf(file, "email template name %q must be lower-case kebab-case, like overdue-reminder", e.Name)
	}
	if strings.TrimSpace(e.Subject) == "" {
		v.errorf(file, "subject is required")
	}
	if strings.TrimSpace(e.Body) == "" {
		v.errorf(file, "body is required")
	}
	var b *Background
	if e.Background != "" {
		if b = v.s.Background(e.Background); b == nil {
			v.errorf(file, "background %q does not exist", e.Background)
		}
	}
	for _, part := range []struct{ what, text string }{{"subject", e.Subject}, {"body", e.Body}} {
		_, names, err := Fill(part.text, nil)
		if err != nil {
			v.errorf(file, "%s: %v", part.what, err)
			continue
		}
		for _, name := range names {
			field, _, _ := strings.Cut(name, ".")
			if b != nil && b.Field(field) == nil {
				v.errorf(file, "%s: {{%s}}: background %s has no field %q", part.what, name, b.ID, field)
			}
		}
	}
}

func (v *validator) errorf(rel, format string, args ...any) {
	v.errs = append(v.errs, &Error{File: filepath.Join(v.s.Dir, rel), Msg: fmt.Sprintf(format, args...)})
}

func (v *validator) stack() {
	const file = "stack.yaml"
	if v.s.Name == "" {
		v.errorf(file, "name is required")
	}
	for _, name := range sortedKeys(v.s.Sources) {
		src := v.s.Sources[name]
		if !idPattern.MatchString(name) {
			v.errorf(file, "source %q: names must be lower-case kebab-case, like billing-db", name)
		}
		if src == nil || src.Kind != SQLite && src.Kind != Postgres && src.Kind != REST {
			v.errorf(file, "source %q: kind must be sqlite, postgres or rest", name)
		}
	}
	if m := v.s.MCP; m != nil {
		if m.Records != "" && m.Records != RecordsNone && m.Records != RecordsRead && m.Records != RecordsWrite {
			v.errorf(file, "mcp: records must be none, read or write, not %q", m.Records)
		}
		seen := map[*Part]bool{}
		for _, name := range m.Actions {
			found := v.s.FindActions(name)
			switch {
			case len(found) == 0:
				v.errorf(file, "mcp: action %q names no part", name)
			case len(found) > 1:
				var where []string
				for _, a := range found {
					where = append(where, a.Owner()+"/"+a.Part.ID)
				}
				v.errorf(file, "mcp: action %q is ambiguous; write one of %s", name, strings.Join(where, ", "))
			case found[0].Part.Kind != "button":
				v.errorf(file, "mcp: action %q is a %s, not a button", name, found[0].Part.Kind)
			case seen[found[0].Part]:
				v.errorf(file, "mcp: action %q is listed twice", name)
			}
			if len(found) == 1 {
				seen[found[0].Part] = true
			}
		}
	}
	if t := v.s.Theme; t != nil {
		if t.Accent != "" && !hexColour.MatchString(t.Accent) {
			v.errorf(file, "theme: accent must be a colour written #rrggbb, like #2f7d6d, not %q", t.Accent)
		}
		if t.Mode != "" && !slices.Contains(ThemeModes, t.Mode) {
			v.errorf(file, "theme: mode must be system, light or dark, not %q", t.Mode)
		}
	}
	if v.s.Start != "" && v.s.Card(v.s.Start) == nil && v.s.Background(v.s.Start) == nil {
		v.errorf(file, "start %q is not a card or background", v.s.Start)
	}
}

func (v *validator) background(b *Background) {
	file := filepath.Join("backgrounds", b.ID, "background.yaml")
	v.id(file, "background", b.ID)
	if b.Name == "" {
		v.errorf(file, "name is required")
	}

	if b.IsBound() {
		src := v.s.Sources[b.Source]
		switch {
		case src == nil:
			v.errorf(file, "source %q is not defined in stack.yaml", b.Source)
		case src.Kind == Postgres && b.Table == "":
			v.errorf(file, "table is required for postgres source %q", b.Source)
		case src.Kind == REST && b.Path == "":
			v.errorf(file, "path is required for rest source %q", b.Source)
		}
		if src != nil && src.Kind != REST && b.Path != "" {
			v.errorf(file, "path is only for rest sources; use table")
		}
		if src != nil && src.Kind == REST && b.Table != "" {
			v.errorf(file, "table is only for postgres and sqlite sources; use path")
		}
		if b.REST != nil {
			if src != nil && src.Kind != REST {
				v.errorf(file, "rest settings are only for rest sources")
			}
			v.rest(file, b)
		}
		if b.Key == "" {
			v.errorf(file, "key is required for a bound background")
		} else if b.Field(b.Key) == nil {
			v.errorf(file, "key %q is not a field", b.Key)
		}
	} else {
		for _, kv := range []struct {
			name string
			set  bool
		}{{"table", b.Table != ""}, {"path", b.Path != ""}, {"rest", b.REST != nil}, {"key", b.Key != ""}} {
			if kv.set {
				v.errorf(file, "%s needs a source", kv.name)
			}
		}
	}

	seen := map[string]bool{}
	for _, f := range b.Fields {
		switch {
		case !fieldPattern.MatchString(f.Name):
			v.errorf(file, "field %q: names must be identifiers (letters, digits, _)", f.Name)
		case seen[f.Name]:
			v.errorf(file, "field %q is defined twice", f.Name)
		}
		seen[f.Name] = true
		if !slices.Contains(fieldTypes, f.Type) {
			v.errorf(file, "field %q: type must be text, number, boolean or date", f.Name)
		}
		if f.Type != Text && len(f.Enum) > 0 {
			v.errorf(file, "field %q: enum is only for text fields", f.Name)
		}
		if f.Type != Text && f.Multiline {
			v.errorf(file, "field %q: multiline is only for text fields", f.Name)
		}
	}

	if b.Layout.Columns < 0 {
		v.errorf(file, "layout columns must be positive")
	}
	v.parts(file, b.Parts, b.Layout.ColumnCount(), b)
	v.unique(file, b.Parts)
	v.seed(b)
}

// rest checks a background's rest settings.
func (v *validator) rest(file string, b *Background) {
	r := b.REST
	paging := r.Paging
	if paging == "" {
		paging = "none"
	}
	if !slices.Contains(PagingStyles, paging) {
		v.errorf(file, "rest paging must be one of none, link, cursor, page")
	}
	if paging == "cursor" && r.Cursor == "" {
		v.errorf(file, "rest paging cursor needs cursor: where the next cursor is in a reply")
	}
	for _, kv := range []struct {
		name, needs string
		set         bool
	}{
		{"cursor", "cursor", r.Cursor != ""},
		{"cursor_param", "cursor", r.CursorParam != ""},
		{"page_param", "page", r.PageParam != ""},
		{"page_size", "page", r.PageSize != 0},
		{"page_size_param", "page", r.PageSizeParam != ""},
	} {
		if kv.set && paging != kv.needs {
			v.errorf(file, "rest %s is only for paging %s", kv.name, kv.needs)
		}
	}
	if r.PageSizeParam != "" && r.PageSize == 0 {
		v.errorf(file, "rest page_size_param needs page_size")
	}
	if r.PageSize < 0 || r.MaxPages < 0 {
		v.errorf(file, "rest page_size and max_pages must be positive")
	}
	for _, f := range r.Filters {
		if b.Field(f) == nil {
			v.errorf(file, "rest filter %q is not a field", f)
		}
	}
}

// seed checks a background's sample records against its schema.
func (v *validator) seed(b *Background) {
	if len(b.Seed) == 0 {
		return
	}
	file := filepath.Join("seed", b.ID+".yaml")
	if !b.IsBound() {
		v.errorf(file, "seed data is only for backgrounds bound to a data source")
		return
	}
	keys := map[string]bool{}
	for i, rec := range b.Seed {
		where := fmt.Sprintf("record %d", i+1)
		for _, name := range sortedKeys(rec) {
			f := b.Field(name)
			switch {
			case f == nil:
				v.errorf(file, "%s: %s has no field %q", where, b.ID, name)
			case !valueMatches(rec[name], f.Type):
				v.errorf(file, "%s: %s must be %s", where, name, f.Type)
			}
		}
		key, ok := rec[b.Key]
		if !ok {
			v.errorf(file, "%s: key %s is missing", where, b.Key)
			continue
		}
		k := fmt.Sprint(key)
		if keys[k] {
			v.errorf(file, "%s: key %s %v is used twice", where, b.Key, key)
		}
		keys[k] = true
	}
}

func (v *validator) card(c *Card) {
	file := filepath.Join("cards", c.ID, "card.yaml")
	v.id(file, "card", c.ID)
	if c.Name == "" {
		v.errorf(file, "name is required")
	}

	var bg *Background
	if c.Background != "" {
		bg = v.s.Background(c.Background)
		switch {
		case bg == nil:
			v.errorf(file, "background %q does not exist", c.Background)
		case bg.IsBound():
			v.errorf(file, "background %q is bound to a data source; its cards are records, not card files", c.Background)
			bg = nil
		}
	}

	columns := DefaultColumns
	if bg != nil {
		columns = bg.Layout.ColumnCount()
	}
	v.parts(file, c.Parts, columns, bg)
	scope := c.Parts
	if bg != nil {
		scope = append(append([]*Part(nil), bg.Parts...), c.Parts...)
	}
	v.unique(file, scope)

	for _, name := range sortedKeys(c.Values) {
		if bg == nil {
			v.errorf(file, "values need a background with fields")
			break
		}
		f := bg.Field(name)
		if f == nil {
			v.errorf(file, "value for %q: background %q has no such field", name, bg.ID)
			continue
		}
		if !valueMatches(c.Values[name], f.Type) {
			v.errorf(file, "value for %q must be %s", name, f.Type)
		}
	}
}

// parts checks each part on its own. bg is the background whose fields
// `bind` may name (nil if none).
func (v *validator) parts(file string, parts []*Part, columns int, bg *Background) {
	for _, p := range parts {
		what := fmt.Sprintf("part %q", p.ID)
		v.id(file, "part", p.ID)
		if !slices.Contains(PartKinds, p.Kind) {
			v.errorf(file, "%s: kind must be one of %v", what, PartKinds)
		}
		if p.Bind != "" {
			switch {
			case p.Kind != "field":
				v.errorf(file, "%s: only field parts can bind", what)
			case bg == nil || bg.Field(p.Bind) == nil:
				v.errorf(file, "%s: bind %q is not a field of the background", what, p.Bind)
			}
		}
		v.props(file, what, p)
		col, span := orDefault(p.Col, 1), orDefault(p.Span, 1)
		switch {
		case p.Row < 1:
			v.errorf(file, "%s: row must be 1 or more", what)
		case p.Col < 0 || p.Span < 0 || p.Height < 0:
			v.errorf(file, "%s: col, span and height must be positive", what)
		case col+span-1 > columns:
			v.errorf(file, "%s: columns %d–%d fall outside the %d-column grid", what, col, col+span-1, columns)
		}
	}
}

// props checks the settings of the parts that have them.
func (v *validator) props(file, what string, p *Part) {
	str := func(key string) (string, bool) {
		val, ok := p.Props[key]
		if !ok {
			return "", true
		}
		s, isStr := val.(string)
		if !isStr {
			v.errorf(file, "%s: %s must be text", what, key)
		}
		return s, isStr
	}
	switch p.Kind {
	case "chart":
		if t, ok := str("type"); ok && t != "" && t != "bar" && t != "line" {
			v.errorf(file, "%s: chart type must be bar or line", what)
		}
		str("x")
		switch y := p.Props["y"].(type) {
		case nil, string:
		case []any:
			// Several series, one per field, in the palette's fixed order.
			if len(y) == 0 || len(y) > MaxSeries {
				v.errorf(file, "%s: y lists 1 to %d fields, not %d", what, MaxSeries, len(y))
			}
			for _, f := range y {
				if _, ok := f.(string); !ok {
					v.errorf(file, "%s: y lists field names, which are text", what)
					break
				}
			}
		default:
			v.errorf(file, "%s: y must be a field name or a list of them", what)
		}
	case "embed":
		if u, ok := str("url"); ok && u != "" && !strings.HasPrefix(u, "https://") && !strings.HasPrefix(u, "http://") {
			v.errorf(file, "%s: url must start with http:// or https://", what)
		}
	case "image":
		v.mediaSrc(file, what, str, "src", "image", true)
		str("alt")
		if f, ok := str("fit"); ok && f != "" && !slices.Contains(ImageFits, f) {
			v.errorf(file, "%s: image fit must be contain or cover", what)
		}
	case "audio":
		v.mediaSrc(file, what, str, "src", "audio", true)
	case "video":
		v.mediaSrc(file, what, str, "src", "video", true)
		v.mediaSrc(file, what, str, "poster", "image", true)
		v.mediaSrc(file, what, str, "captions", "captions", false)
	case "button":
		if t, ok := str("tone"); ok && t != "" && !slices.Contains(ButtonTones, t) {
			v.errorf(file, "%s: button tone must be default, primary or danger", what)
		}
	case "text":
		if t, ok := str("tone"); ok && t != "" && !slices.Contains(TextTones, t) {
			v.errorf(file, "%s: text tone must be default, info, success, warning or danger", what)
		}
		if s, ok := str("style"); ok && s != "" && !slices.Contains(TextStyles, s) {
			v.errorf(file, "%s: text style must be body, heading or note", what)
		}
		if a, ok := str("align"); ok && a != "" && !slices.Contains(TextAligns, a) {
			v.errorf(file, "%s: text align must be left, center or right", what)
		}
	}
}

// unique checks part IDs, and same-kind labels, are unique within one scope
// (a card plus its background).
func (v *validator) unique(file string, parts []*Part) {
	ids := map[string]bool{}
	labels := map[string]bool{}
	for _, p := range parts {
		if ids[p.ID] {
			v.errorf(file, "part ID %q is used twice", p.ID)
		}
		ids[p.ID] = true
		if p.Label == "" {
			continue
		}
		key := p.Kind + " " + p.Label
		if labels[key] {
			v.errorf(file, "two %s parts are labelled %q; scripts could not tell them apart", p.Kind, p.Label)
		}
		labels[key] = true
	}
}

func (v *validator) id(file, what, id string) {
	if !idPattern.MatchString(id) {
		v.errorf(file, "%s ID %q must be lower-case kebab-case, like refund-request", what, id)
	}
}

func orDefault(n, def int) int {
	if n == 0 {
		return def
	}
	return n
}

// valueMatches reports whether a YAML value suits a field type.
func valueMatches(val any, typ string) bool {
	switch typ {
	case Text:
		_, ok := val.(string)
		return ok
	case Number:
		switch val.(type) {
		case int, int64, uint64, float64:
			return true
		}
	case Boolean:
		_, ok := val.(bool)
		return ok
	case Date:
		switch d := val.(type) {
		case time.Time:
			return true
		case string:
			for _, layout := range []string{time.DateOnly, time.RFC3339} {
				if _, err := time.Parse(layout, d); err == nil {
					return true
				}
			}
		}
	}
	return false
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// mediaExamples name a file of each kind, for error messages.
var mediaExamples = map[string]string{
	"image":    "assets/ship.png (png, jpg, gif, webp or svg)",
	"audio":    "assets/theme.mp3 (mp3, m4a, ogg or wav)",
	"video":    "assets/intro.mp4 (mp4 or webm)",
	"captions": "assets/intro.vtt (WebVTT)",
}

// mediaSrc checks a part setting that names a file: one of the stack's
// assets of the right kind, or, if web is true, an https:// address.
func (v *validator) mediaSrc(file, what string, str func(string) (string, bool), key, kind string, web bool) {
	src, ok := str(key)
	if !ok || src == "" {
		return
	}
	switch {
	case strings.HasPrefix(src, "assets/"):
		if !v.s.HasAsset(src) {
			v.errorf(file, "%s: %s %q is not a file in the stack's assets/", what, key, src)
		} else if AssetKind(src) != kind {
			v.errorf(file, "%s: %s must be %s, not %s", what, key, mediaExamples[kind], src)
		}
	case web && strings.HasPrefix(src, "https://"):
	case web:
		v.errorf(file, "%s: %s must be a file in assets/, like %s, or start with https://", what, key, mediaExamples[kind])
	default:
		v.errorf(file, "%s: %s must be a file in assets/, like %s", what, key, mediaExamples[kind])
	}
}
