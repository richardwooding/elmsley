// Package edit changes stacks through small, structured operations: add a
// part, move it, change its label, set a script, add a card. The editor UI
// sends these, and later the AI authoring agent will too (DESIGN.md §6), so
// every change to a stack is a reviewable, validated step.
//
// Apply changes a stack in memory and validates the result; the caller saves
// it. An operation that would leave the stack invalid is refused.
package edit

import (
	"cmp"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/richardwooding/elmsley/internal/stack"
)

// Op is one edit. Which fields matter depends on Op.Op:
//
//	addPart     card|background, set (kind required), part (optional ID)
//	updatePart  card|background, part, set
//	deletePart  card|background, part
//	setScript   card|background (neither: the stack), part (optional), script ("" removes it)
//	addCard     name, card (optional ID), background (optional, unbound)
//	renameCard  card, name
//	deleteCard  card
//	addField          background, fieldSet (name and type required)
//	updateField       background, field, fieldSet (a new name renames it)
//	deleteField       background, field
//	updateBackground  background, backgroundSet
//	setSource         name, kind (sqlite | postgres | rest; "" removes the source)
//	addBackground     backgroundSet (name required; source, table, key), fields,
//	                  background (optional ID): a record type, or with no source a
//	                  template for cards
//	deleteBackground  background: not while cards use it; its sample records go too
//	setSeed           background (bound), records: replaces its sample records
//	                  (at most MaxSeedRecords; [] removes them)
//	setMCP      mcpSet: records (none | read | write) and/or the whole actions list
//	setAction   card|background, part (a button), agents (true lists it as an
//	            action, written as its bare ID when that is unambiguous)
//	setEmail    name, emailSet (subject and body required for a new template)
//	deleteEmail name
//	setTheme    themeSet: accent ("#rrggbb", "" for Elmsley's) and/or mode
//	addAsset    name (a file name, e.g. "ship.png"), data (base64): adds a
//	            picture, audio, video or captions file to assets/ under a
//	            safe, unused name (Result.Asset)
//	deleteAsset name ("assets/ship.png"): not while a part uses it
//
// Every op keeps the stack's mcp actions in step: an entry whose button is
// deleted (or is no longer a button) goes, and a bare ID another part makes
// ambiguous becomes owner/part.
type Op struct {
	Op            string             `json:"op"`
	Card          string             `json:"card,omitempty"`
	Background    string             `json:"background,omitempty"`
	Part          string             `json:"part,omitempty"`
	Set           *PartChanges       `json:"set,omitempty"`
	Script        *string            `json:"script,omitempty"`
	Name          string             `json:"name,omitempty"`
	Field         string             `json:"field,omitempty"`
	FieldSet      *FieldChanges      `json:"fieldSet,omitempty"`
	BackgroundSet *BackgroundChanges `json:"backgroundSet,omitempty"`
	Kind          string             `json:"kind,omitempty"`
	MCPSet        *MCPChanges        `json:"mcpSet,omitempty"`
	EmailSet      *EmailChanges      `json:"emailSet,omitempty"`
	Agents        *bool              `json:"agents,omitempty"`
	Data          string             `json:"data,omitempty"`
	ThemeSet      *ThemeChanges      `json:"themeSet,omitempty"`
	Fields        []FieldChanges     `json:"fields,omitempty"`  // addBackground: its fields
	Records       []map[string]any   `json:"records,omitempty"` // setSeed: the sample records
}

// ThemeChanges are the theme settings a setTheme edit changes; nil fields
// stay as they are, and "" resets one.
type ThemeChanges struct {
	Accent *string `json:"accent,omitempty"`
	Mode   *string `json:"mode,omitempty"`
}

// EmailChanges are the email template settings a setEmail edit changes;
// nil fields stay as they are.
type EmailChanges struct {
	Subject    *string `json:"subject,omitempty"`
	Body       *string `json:"body,omitempty"`
	Background *string `json:"background,omitempty"`
}

// MCPChanges are the mcp settings a setMCP edit changes; nil fields stay as
// they are.
type MCPChanges struct {
	Records *string   `json:"records,omitempty"`
	Actions *[]string `json:"actions,omitempty"`
}

// PartChanges are the part settings an edit changes; nil fields stay as
// they are.
type PartChanges struct {
	Kind    *string        `json:"kind,omitempty"`
	Label   *string        `json:"label,omitempty"`
	Bind    *string        `json:"bind,omitempty"`
	Row     *int           `json:"row,omitempty"`
	Col     *int           `json:"col,omitempty"`
	Span    *int           `json:"span,omitempty"`
	Height  *int           `json:"height,omitempty"`
	Visible *bool          `json:"visible,omitempty"`
	Enabled *bool          `json:"enabled,omitempty"`
	Props   map[string]any `json:"props,omitempty"`
}

// Result reports what an edit created.
type Result struct {
	Part       string `json:"part,omitempty"`
	Card       string `json:"card,omitempty"`
	Background string `json:"background,omitempty"` // addBackground: the new background's ID
	Asset      string `json:"asset,omitempty"`      // addAsset: the new asset's path
}

// Apply performs op on s and validates the result. On error s may be
// partly changed, so callers apply edits to a fresh copy of the stack.
func Apply(s *stack.Stack, op Op) (Result, error) {
	before := resolveActions(s)
	res, err := apply(s, op)
	if err != nil {
		return Result{}, err
	}
	if op.Op != "setMCP" {
		followActions(s, before)
	}
	if errs := stack.Validate(s); len(errs) > 0 {
		msgs := make([]string, len(errs))
		for i, e := range errs {
			msgs[i] = e.Msg
		}
		return Result{}, fmt.Errorf("%s", strings.Join(msgs, "; "))
	}
	return res, nil
}

func apply(s *stack.Stack, op Op) (Result, error) {
	if res, ok, err := applySchema(s, op); ok {
		return res, err
	}
	switch op.Op {
	case "setMCP":
		c := op.MCPSet
		if c == nil {
			return Result{}, errors.New("setMCP needs mcpSet")
		}
		m := stack.MCP{}
		if s.MCP != nil {
			m = *s.MCP
		}
		if c.Records != nil {
			m.Records = *c.Records
		}
		if c.Actions != nil {
			m.Actions = slices.Clone(*c.Actions)
		}
		setMCP(s, m)
		return Result{}, nil

	case "setEmail":
		c := op.EmailSet
		if c == nil {
			return Result{}, errors.New("setEmail needs emailSet")
		}
		e := s.Email(op.Name)
		if e == nil {
			if c.Subject == nil || c.Body == nil {
				return Result{}, fmt.Errorf("a new email template needs emailSet.subject and emailSet.body")
			}
			e = &stack.Email{Name: op.Name}
			s.Emails = append(s.Emails, e)
			slices.SortFunc(s.Emails, func(a, b *stack.Email) int { return strings.Compare(a.Name, b.Name) })
		}
		for _, kv := range []struct {
			dst *string
			src *string
		}{{&e.Subject, c.Subject}, {&e.Body, c.Body}, {&e.Background, c.Background}} {
			if kv.src != nil {
				*kv.dst = *kv.src
			}
		}
		return Result{}, nil

	case "deleteEmail":
		i := slices.IndexFunc(s.Emails, func(e *stack.Email) bool { return e.Name == op.Name })
		if i < 0 {
			return Result{}, fmt.Errorf("no email template %q", op.Name)
		}
		s.Emails = slices.Delete(s.Emails, i, i+1)
		return Result{}, nil

	case "setTheme":
		c := op.ThemeSet
		if c == nil {
			return Result{}, errors.New("setTheme needs themeSet")
		}
		t := stack.Theme{}
		if s.Theme != nil {
			t = *s.Theme
		}
		if c.Accent != nil {
			t.Accent = strings.ToLower(*c.Accent)
		}
		if c.Mode != nil {
			t.Mode = *c.Mode
			if t.Mode == "system" {
				t.Mode = ""
			}
		}
		s.Theme = &t
		if t == (stack.Theme{}) {
			s.Theme = nil
		}
		return Result{}, nil

	case "addAsset":
		rel, data, err := newAsset(s, op.Name, op.Data)
		if err != nil {
			return Result{}, err
		}
		s.Assets = append(slices.Clone(s.Assets), rel)
		slices.Sort(s.Assets)
		if s.AssetData == nil {
			s.AssetData = map[string][]byte{}
		}
		s.AssetData[rel] = data
		return Result{Asset: rel}, nil

	case "deleteAsset":
		if !s.HasAsset(op.Name) {
			return Result{}, fmt.Errorf("no asset %q", op.Name)
		}
		if where := assetUsers(s, op.Name); len(where) > 0 {
			return Result{}, fmt.Errorf("%s is shown by %s; change those first", op.Name, strings.Join(where, ", "))
		}
		i := slices.Index(s.Assets, op.Name)
		s.Assets = slices.Delete(slices.Clone(s.Assets), i, i+1)
		return Result{}, nil

	case "setAction":
		if op.Agents == nil {
			return Result{}, errors.New("setAction needs agents (true or false)")
		}
		parts, err := owner(s, op)
		if err != nil {
			return Result{}, err
		}
		p := findPart(*parts, op.Part)
		if p == nil {
			return Result{}, fmt.Errorf("no part %q", op.Part)
		}
		if p.Kind != "button" {
			return Result{}, fmt.Errorf("only buttons can be pressed by agents; %s is a %s", p.ID, p.Kind)
		}
		m := stack.MCP{}
		if s.MCP != nil {
			m = *s.MCP
		}
		listed := slices.IndexFunc(m.Actions, func(name string) bool {
			found := s.FindActions(name)
			return len(found) == 1 && found[0].Part == p
		})
		switch {
		case *op.Agents && listed < 0:
			name := p.ID
			if len(s.FindActions(name)) > 1 {
				name = cmp.Or(op.Card, op.Background) + "/" + p.ID
			}
			m.Actions = append(slices.Clone(m.Actions), name)
		case !*op.Agents && listed >= 0:
			m.Actions = slices.Delete(slices.Clone(m.Actions), listed, listed+1)
		}
		setMCP(s, m)
		return Result{Part: p.ID}, nil

	case "addPart":
		parts, err := owner(s, op)
		if err != nil {
			return Result{}, err
		}
		if op.Set == nil || op.Set.Kind == nil {
			return Result{}, errors.New("addPart needs set.kind")
		}
		id := op.Part
		if id == "" {
			id = freshID(*op.Set.Kind, func(id string) bool { return findPart(*parts, id) != nil })
		}
		if findPart(*parts, id) != nil {
			return Result{}, fmt.Errorf("there is already a part %q", id)
		}
		p := &stack.Part{ID: id, Row: nextRow(*parts)}
		change(p, op.Set)
		*parts = append(*parts, p)
		return Result{Part: id}, nil

	case "updatePart":
		parts, err := owner(s, op)
		if err != nil {
			return Result{}, err
		}
		p := findPart(*parts, op.Part)
		if p == nil {
			return Result{}, fmt.Errorf("no part %q", op.Part)
		}
		if op.Set == nil {
			return Result{}, errors.New("updatePart needs set")
		}
		change(p, op.Set)
		return Result{Part: p.ID}, nil

	case "deletePart":
		parts, err := owner(s, op)
		if err != nil {
			return Result{}, err
		}
		for i, p := range *parts {
			if p.ID == op.Part {
				*parts = append((*parts)[:i:i], (*parts)[i+1:]...)
				return Result{}, nil
			}
		}
		return Result{}, fmt.Errorf("no part %q", op.Part)

	case "setScript":
		if op.Script == nil {
			return Result{}, errors.New("setScript needs script")
		}
		target, path, err := scriptSlot(s, op)
		if err != nil {
			return Result{}, err
		}
		if strings.TrimSpace(*op.Script) == "" {
			*target = nil
		} else {
			src := *op.Script
			if !strings.HasSuffix(src, "\n") {
				src += "\n"
			}
			*target = &stack.Script{Path: path, Source: []byte(src)}
		}
		return Result{}, nil

	case "addCard":
		if strings.TrimSpace(op.Name) == "" {
			return Result{}, errors.New("addCard needs a name")
		}
		id := op.Card
		if id == "" {
			id = freshID(kebab(op.Name), func(id string) bool { return s.Card(id) != nil || s.Background(id) != nil })
		}
		if s.Card(id) != nil {
			return Result{}, fmt.Errorf("there is already a card %q", id)
		}
		c := &stack.Card{ID: id, Name: op.Name, Background: op.Background}
		s.Cards = append(s.Cards, c)
		sortCards(s)
		return Result{Card: id}, nil

	case "renameCard":
		c := s.Card(op.Card)
		if c == nil {
			return Result{}, fmt.Errorf("no card %q", op.Card)
		}
		if strings.TrimSpace(op.Name) == "" {
			return Result{}, errors.New("a card needs a name")
		}
		c.Name = op.Name
		return Result{Card: c.ID}, nil

	case "deleteCard":
		for i, c := range s.Cards {
			if c.ID == op.Card {
				s.Cards = append(s.Cards[:i:i], s.Cards[i+1:]...)
				if s.Start == c.ID {
					s.Start = ""
				}
				return Result{}, nil
			}
		}
		return Result{}, fmt.Errorf("no card %q", op.Card)
	}
	return Result{}, fmt.Errorf("unknown edit %q", op.Op)
}

// owner returns the part list of the card or background an op names.
func owner(s *stack.Stack, op Op) (*[]*stack.Part, error) {
	switch {
	case op.Card != "" && op.Background != "":
		return nil, errors.New("name a card or a background, not both")
	case op.Card != "":
		c := s.Card(op.Card)
		if c == nil {
			return nil, fmt.Errorf("no card %q", op.Card)
		}
		return &c.Parts, nil
	case op.Background != "":
		b := s.Background(op.Background)
		if b == nil {
			return nil, fmt.Errorf("no background %q", op.Background)
		}
		return &b.Parts, nil
	}
	return nil, errors.New("name the card or background the part belongs to")
}

// scriptSlot returns where an op's script lives and its file path.
func scriptSlot(s *stack.Stack, op Op) (**stack.Script, string, error) {
	if op.Card == "" && op.Background == "" {
		if op.Part != "" {
			return nil, "", errors.New("the stack has no parts; name a card or background")
		}
		return &s.Script, "stack.pat", nil
	}
	parts, err := owner(s, op)
	if err != nil {
		return nil, "", err
	}
	base := "backgrounds/" + op.Background
	own := "background.pat"
	var script **stack.Script
	if op.Card != "" {
		base, own = "cards/"+op.Card, "card.pat"
		script = &s.Card(op.Card).Script
	} else {
		script = &s.Background(op.Background).Script
	}
	if op.Part == "" {
		return script, base + "/" + own, nil
	}
	p := findPart(*parts, op.Part)
	if p == nil {
		return nil, "", fmt.Errorf("no part %q", op.Part)
	}
	return &p.Script, base + "/parts/" + p.ID + ".pat", nil
}

func change(p *stack.Part, c *PartChanges) {
	set := func(dst *string, src *string) {
		if src != nil {
			*dst = *src
		}
	}
	setInt := func(dst *int, src *int) {
		if src != nil {
			*dst = *src
		}
	}
	set(&p.Kind, c.Kind)
	set(&p.Label, c.Label)
	set(&p.Bind, c.Bind)
	setInt(&p.Row, c.Row)
	setInt(&p.Col, c.Col)
	setInt(&p.Span, c.Span)
	setInt(&p.Height, c.Height)
	if c.Visible != nil {
		p.Visible = boolOrNil(*c.Visible)
	}
	if c.Enabled != nil {
		p.Enabled = boolOrNil(*c.Enabled)
	}
	if c.Props != nil {
		if len(c.Props) == 0 {
			p.Props = nil
		} else {
			p.Props = c.Props
		}
	}
}

// boolOrNil stores the default (true) as nil, so it is left out of the YAML.
func boolOrNil(b bool) *bool {
	if b {
		return nil
	}
	return &b
}

func findPart(parts []*stack.Part, id string) *stack.Part {
	for _, p := range parts {
		if p.ID == id {
			return p
		}
	}
	return nil
}

// nextRow is the first grid row below every part.
func nextRow(parts []*stack.Part) int {
	row := 1
	for _, p := range parts {
		h := p.Height
		if h == 0 {
			h = 1
		}
		if p.Row+h > row {
			row = p.Row + h
		}
	}
	return row
}

// freshID returns base, or base-2, base-3, … if taken.
func freshID(base string, taken func(string) bool) string {
	if base == "" {
		base = "item"
	}
	if !taken(base) {
		return base
	}
	for i := 2; ; i++ {
		if id := fmt.Sprintf("%s-%d", base, i); !taken(id) {
			return id
		}
	}
}

var nonAlnum = regexp.MustCompile(`[^a-z0-9]+`)

// kebab turns a display name into an ID: "Refund Summary" → "refund-summary".
func kebab(name string) string {
	id := strings.Trim(nonAlnum.ReplaceAllString(strings.ToLower(name), "-"), "-")
	if id != "" && (id[0] < 'a' || id[0] > 'z') {
		id = "card-" + id
	}
	return id
}

// sortCards keeps cards in ID order, as Load returns them.
func sortCards(s *stack.Stack) {
	slices.SortFunc(s.Cards, func(a, b *stack.Card) int { return strings.Compare(a.ID, b.ID) })
}

// setMCP sets the stack's mcp section, removing it when it offers nothing.
func setMCP(s *stack.Stack, m stack.MCP) {
	if (m.Records == "" || m.Records == stack.RecordsNone) && len(m.Actions) == 0 {
		s.MCP = nil
		return
	}
	if m.Records == stack.RecordsNone {
		m.Records = ""
	}
	s.MCP = &m
}

// resolveActions records which button each mcp action entry names, as
// owner/part, before an edit.
func resolveActions(s *stack.Stack) map[string]string {
	out := map[string]string{}
	if s.MCP == nil {
		return out
	}
	for _, name := range s.MCP.Actions {
		if found := s.FindActions(name); len(found) == 1 {
			out[name] = found[0].Owner() + "/" + found[0].Part.ID
		}
	}
	return out
}

// followActions keeps the mcp actions pointing at the buttons they named
// before an edit: an entry made ambiguous by a new part is written in full,
// and one whose button is gone (or is no longer a button) is dropped.
func followActions(s *stack.Stack, before map[string]string) {
	if s.MCP == nil || len(s.MCP.Actions) == 0 {
		return
	}
	var kept []string
	for _, name := range s.MCP.Actions {
		was, ok := before[name]
		if !ok {
			kept = append(kept, name) // already invalid; validation says so
			continue
		}
		found := s.FindActions(name)
		if len(found) > 1 {
			name = was
			found = s.FindActions(name)
		}
		if len(found) == 1 && found[0].Owner()+"/"+found[0].Part.ID == was && found[0].Part.Kind == "button" {
			kept = append(kept, name)
		}
	}
	m := *s.MCP
	m.Actions = kept
	setMCP(s, m)
}

// The largest file an edit may add: a picture, or audio or video, or
// captions. Larger files can be put in assets/ directly.
const (
	MaxAssetSize    = 5 << 20
	MaxMediaSize    = 25 << 20
	MaxCaptionsSize = 1 << 20
)

// maxSize is the largest upload of an asset kind.
func maxSize(kind string) int {
	switch kind {
	case "audio", "video":
		return MaxMediaSize
	case "captions":
		return MaxCaptionsSize
	}
	return MaxAssetSize
}

var unsafeName = regexp.MustCompile(`[^a-z0-9._-]+`)

// newAsset checks an uploaded picture and picks its path: the file name in
// lower-case kebab-case, numbered if it is taken ("ship-2.png").
func newAsset(s *stack.Stack, name, encoded string) (string, []byte, error) {
	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", nil, errors.New("addAsset: data must be base64")
	}
	if len(data) == 0 {
		return "", nil, errors.New("the file is empty")
	}
	base := path.Base(strings.ReplaceAll(name, "\\", "/"))
	ext := strings.ToLower(path.Ext(base))
	typ := stack.AssetTypes[ext]
	if typ == "" {
		return "", nil, fmt.Errorf("%q is not a file Elmsley can use; pictures are png, jpg, gif, webp or svg, audio mp3, m4a, ogg or wav, video mp4 or webm, and captions vtt", base)
	}
	if max := maxSize(stack.AssetKind(base)); len(data) > max {
		return "", nil, fmt.Errorf("%s is %.1f MB; the most is %d MB (larger files can be put in the stack's assets/ directly)", base, float64(len(data))/(1<<20), max>>20)
	}
	if !looksLike(data, typ) {
		return "", nil, fmt.Errorf("%q is not a %s file", base, strings.TrimPrefix(ext, "."))
	}
	stem := strings.Trim(unsafeName.ReplaceAllString(strings.ToLower(strings.TrimSuffix(base, path.Ext(base))), "-"), "-.")
	if stem == "" {
		stem = "picture"
	}
	if ext == ".jpeg" {
		ext = ".jpg"
	}
	rel := "assets/" + stem + ext
	for n := 2; s.HasAsset(rel); n++ {
		rel = fmt.Sprintf("assets/%s-%d%s", stem, n, ext)
	}
	return rel, data, nil
}

// looksLike reports whether data's content matches the media type its name
// claims, so a renamed file of another kind is refused.
func looksLike(data []byte, typ string) bool {
	at := func(i int, sig string) bool { return len(data) >= i+len(sig) && string(data[i:i+len(sig)]) == sig }
	switch typ {
	case "image/svg+xml":
		head := strings.ToLower(string(data[:min(len(data), 1024)]))
		return strings.Contains(head, "<svg")
	case "audio/mpeg": // an ID3 tag, or straight into an MPEG frame
		return at(0, "ID3") || len(data) > 1 && data[0] == 0xFF && data[1]&0xE0 == 0xE0
	case "audio/mp4", "video/mp4":
		return at(4, "ftyp")
	case "audio/ogg":
		return at(0, "OggS")
	case "audio/wav":
		return at(0, "RIFF") && at(8, "WAVE")
	case "video/webm":
		return at(0, "\x1a\x45\xdf\xa3")
	case "text/vtt":
		return at(0, "WEBVTT") || at(0, "\xef\xbb\xbfWEBVTT")
	}
	return http.DetectContentType(data) == typ
}

// assetUsers names the parts that show the asset: as an image's or a
// medium's src, or a video's poster or captions.
func assetUsers(s *stack.Stack, rel string) []string {
	var out []string
	check := func(owner string, parts []*stack.Part) {
		for _, p := range parts {
			for _, key := range []string{"src", "poster", "captions"} {
				if v, _ := p.Props[key].(string); v == rel {
					out = append(out, fmt.Sprintf("part %s on %s", p.ID, owner))
					break
				}
			}
		}
	}
	for _, b := range s.Backgrounds {
		check("background "+b.ID, b.Parts)
	}
	for _, c := range s.Cards {
		check("card "+c.ID, c.Parts)
	}
	return out
}
