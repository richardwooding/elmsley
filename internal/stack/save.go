package stack

import (
	"bytes"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Save writes s to dir in the stack format. Only files whose content
// changed are written, and a YAML file that changed is updated in place:
// comments, key order, quoting and flow style survive wherever the content
// they belong to is unchanged. New files are written in a fixed style.
//
// Files for things no longer in s are removed: the YAML, scripts and seed
// files of deleted backgrounds, cards and parts, and scripts set to nil.
// Only files the stack format owns are removed, so notes or other files kept
// alongside are left alone, as is a directory that still holds them.
func Save(s *Stack, dir string) error {
	w := &writer{dir: dir}
	w.prune(s)
	w.yaml("stack.yaml", s)
	w.script("stack.pat", s.Script)
	for _, b := range s.Backgrounds {
		base := filepath.Join("backgrounds", b.ID)
		w.yaml(filepath.Join(base, "background.yaml"), b)
		w.script(filepath.Join(base, "background.pat"), b.Script)
		w.partScripts(base, b.Parts)
	}
	for _, b := range s.Backgrounds {
		if len(b.Seed) > 0 {
			order := make([]string, len(b.Fields))
			for i, f := range b.Fields {
				order[i] = f.Name
			}
			w.yaml(filepath.Join("seed", b.ID+".yaml"), b.Seed, order...)
		}
	}
	for _, c := range s.Cards {
		base := filepath.Join("cards", c.ID)
		w.yaml(filepath.Join(base, "card.yaml"), c)
		w.script(filepath.Join(base, "card.pat"), c.Script)
		w.partScripts(base, c.Parts)
	}
	for _, e := range s.Emails {
		w.yaml(filepath.Join("emails", e.Name+".yaml"), e)
	}
	for _, rel := range slices.Sorted(maps.Keys(s.AssetData)) {
		w.write(filepath.FromSlash(rel), s.AssetData[rel])
	}
	return w.err
}

type writer struct {
	dir string
	err error
}

// write writes data to rel, unless it already holds exactly that.
func (w *writer) write(rel string, data []byte) {
	if w.err != nil {
		return
	}
	path := filepath.Join(w.dir, rel)
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, data) {
		return
	}
	if w.err = os.MkdirAll(filepath.Dir(path), 0o755); w.err != nil {
		return
	}
	w.err = os.WriteFile(path, data, 0o644)
}

// yaml writes v to rel as YAML. If the file already holds the same content,
// however it is laid out, it is left alone; if it differs, it is updated in
// place (see merge). Keys of the records in a seed list follow keyOrder.
func (w *writer) yaml(rel string, v any, keyOrder ...string) {
	if w.err != nil {
		return
	}
	node, err := toNode(v, keyOrder)
	if err != nil {
		w.err = err
		return
	}
	data, err := marshal(node)
	if err != nil {
		w.err = err
		return
	}
	old, err := os.ReadFile(filepath.Join(w.dir, rel))
	if err != nil {
		w.write(rel, data)
		return
	}
	// Read the old file as the same type and render it the same way: if the
	// result matches, nothing but its formatting differs.
	prev := reflect.New(reflect.TypeOf(v))
	if yaml.Unmarshal(old, prev.Interface()) == nil {
		if n, err := toNode(prev.Elem().Interface(), keyOrder); err == nil {
			if same, err := marshal(n); err == nil && bytes.Equal(same, data) {
				return
			}
		}
	}
	var doc yaml.Node
	if yaml.Unmarshal(old, &doc) == nil && doc.Kind == yaml.DocumentNode && len(doc.Content) == 1 {
		doc.Content[0] = merge(doc.Content[0], node)
		if merged, err := marshal(&doc); err == nil {
			data = restoreBlankLines(old, merged)
		}
	}
	w.write(rel, data)
}

// toNode encodes v as a YAML node, writing midnight-UTC timestamps as dates
// and ordering the keys of mappings in a list by keyOrder.
func toNode(v any, keyOrder []string) (*yaml.Node, error) {
	var n yaml.Node
	if err := n.Encode(v); err != nil {
		return nil, err
	}
	tidyDates(&n)
	if len(keyOrder) > 0 && n.Kind == yaml.SequenceNode {
		for _, m := range n.Content {
			orderKeys(m, keyOrder)
		}
	}
	return &n, nil
}

func marshal(n *yaml.Node) ([]byte, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(n); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// tidyDates writes timestamps at midnight UTC, which is how YAML dates such
// as 2026-11-20 decode, as dates again.
func tidyDates(n *yaml.Node) {
	if n.Kind == yaml.ScalarNode && n.Tag == "!!timestamp" {
		n.Value = strings.TrimSuffix(n.Value, "T00:00:00Z")
	}
	for _, c := range n.Content {
		tidyDates(c)
	}
}

// orderKeys sorts a mapping's keys by their place in order; keys not in it
// keep their order, after the rest.
func orderKeys(m *yaml.Node, order []string) {
	if m.Kind != yaml.MappingNode {
		return
	}
	rank := func(k string) int {
		if i := slices.Index(order, k); i >= 0 {
			return i
		}
		return len(order)
	}
	pairs := make([][2]*yaml.Node, 0, len(m.Content)/2)
	for i := 0; i+1 < len(m.Content); i += 2 {
		pairs = append(pairs, [2]*yaml.Node{m.Content[i], m.Content[i+1]})
	}
	slices.SortStableFunc(pairs, func(a, b [2]*yaml.Node) int { return rank(a[0].Value) - rank(b[0].Value) })
	m.Content = m.Content[:0]
	for _, p := range pairs {
		m.Content = append(m.Content, p[0], p[1])
	}
}

// merge updates old, a node read from a file, to hold new's content. What
// is unchanged keeps old's nodes, with their comments and style: mapping
// keys stay in old's order (new keys go at the end), list items are matched
// by their id where they have one, and scalars equal in value are kept as
// written. An empty one-line list or mapping (`parts: []`) that gains
// content is written out in block style, not as one long line.
func merge(old, new *yaml.Node) *yaml.Node {
	if old.Kind != new.Kind || old.Kind == yaml.AliasNode || old.Kind == yaml.DocumentNode {
		return withComments(new, old)
	}
	if (old.Kind == yaml.MappingNode || old.Kind == yaml.SequenceNode) && len(old.Content) == 0 && len(new.Content) > 0 {
		old.Style &^= yaml.FlowStyle
	}
	switch new.Kind {
	case yaml.MappingNode:
		newVals := map[string]*yaml.Node{}
		var newKeys []*yaml.Node
		for i := 0; i+1 < len(new.Content); i += 2 {
			newVals[new.Content[i].Value] = new.Content[i+1]
			newKeys = append(newKeys, new.Content[i])
		}
		var out []*yaml.Node
		seen := map[string]bool{}
		for i := 0; i+1 < len(old.Content); i += 2 {
			k := old.Content[i]
			if nv, ok := newVals[k.Value]; ok && !seen[k.Value] {
				seen[k.Value] = true
				out = append(out, k, merge(old.Content[i+1], nv))
			}
		}
		for _, k := range newKeys {
			if !seen[k.Value] {
				out = append(out, k, newVals[k.Value])
			}
		}
		old.Content = out
		return old
	case yaml.SequenceNode:
		byID := map[string]*yaml.Node{}
		for _, item := range old.Content {
			if id := idOf(item); id != "" {
				byID[id] = item
			}
		}
		out := make([]*yaml.Node, len(new.Content))
		for i, item := range new.Content {
			switch id := idOf(item); {
			case id != "" && byID[id] != nil:
				out[i] = merge(byID[id], item)
			case id == "" && i < len(old.Content) && idOf(old.Content[i]) == "":
				out[i] = merge(old.Content[i], item)
			default:
				out[i] = item
			}
		}
		old.Content = out
		return old
	case yaml.ScalarNode:
		var a, b any
		if old.Decode(&a) == nil && new.Decode(&b) == nil && reflect.DeepEqual(a, b) {
			return old
		}
	}
	return withComments(new, old)
}

// restoreBlankLines puts back the blank lines of old that the YAML encoder
// drops: one goes between two lines of out wherever old had blank lines
// between the same two lines. Matching moves forward through both, so each
// blank line lands once and in order. If the result reads differently (a
// blank line inside a block scalar), out is returned unchanged.
func restoreBlankLines(old, out []byte) []byte {
	oldLines := strings.Split(string(old), "\n")
	lines := strings.Split(string(out), "\n")
	var res []string
	j := 0 // next line of out to copy
	for i := 1; i < len(oldLines)-1; i++ {
		if strings.TrimSpace(oldLines[i]) != "" || strings.TrimSpace(oldLines[i-1]) == "" {
			continue
		}
		prev := oldLines[i-1]
		k := i + 1
		for k < len(oldLines) && strings.TrimSpace(oldLines[k]) == "" {
			k++
		}
		if k == len(oldLines) {
			break
		}
		next := oldLines[k]
		for m := j; m+1 < len(lines); m++ {
			if lines[m] == prev && lines[m+1] == next {
				res = append(res, lines[j:m+1]...)
				res = append(res, "")
				j = m + 1
				break
			}
		}
	}
	res = append(res, lines[j:]...)
	restored := []byte(strings.Join(res, "\n"))
	var a, b any
	if yaml.Unmarshal(out, &a) != nil || yaml.Unmarshal(restored, &b) != nil || !reflect.DeepEqual(a, b) {
		return out
	}
	return restored
}

func withComments(n, from *yaml.Node) *yaml.Node {
	n.HeadComment, n.LineComment, n.FootComment = from.HeadComment, from.LineComment, from.FootComment
	return n
}

// idOf identifies a list item: a mapping's id (parts, seed records) or name
// (fields); "" for anything else.
func idOf(n *yaml.Node) string {
	if n.Kind != yaml.MappingNode {
		return ""
	}
	for _, key := range []string{"id", "name"} {
		for i := 0; i+1 < len(n.Content); i += 2 {
			if n.Content[i].Value == key {
				return key + ":" + n.Content[i+1].Value
			}
		}
	}
	return ""
}

func (w *writer) script(rel string, s *Script) {
	if s != nil {
		w.write(rel, s.Source)
	}
}

func (w *writer) partScripts(base string, parts []*Part) {
	for _, p := range parts {
		w.script(filepath.Join(base, "parts", p.ID+".pat"), p.Script)
	}
}

// prune removes files that s no longer accounts for.
func (w *writer) prune(s *Stack) {
	if s.Script == nil {
		w.remove("stack.pat")
	}
	for _, kind := range []string{"backgrounds", "cards"} {
		entries, err := os.ReadDir(filepath.Join(w.dir, kind))
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			id := e.Name()
			base := filepath.Join(kind, id)
			yamlName, patName := "background.yaml", "background.pat"
			var script *Script
			var parts []*Part
			exists := false
			if kind == "cards" {
				yamlName, patName = "card.yaml", "card.pat"
				if c := s.Card(id); c != nil {
					exists, script, parts = true, c.Script, c.Parts
				}
			} else if b := s.Background(id); b != nil {
				exists, script, parts = true, b.Script, b.Parts
			}
			if !exists {
				w.remove(filepath.Join(base, yamlName))
				w.remove(filepath.Join(base, patName))
				w.pruneParts(base, nil)
				w.removeDirIfEmpty(filepath.Join(base, "parts"))
				w.removeDirIfEmpty(base)
				continue
			}
			if script == nil {
				w.remove(filepath.Join(base, patName))
			}
			w.pruneParts(base, parts)
		}
	}
	seeds, _ := os.ReadDir(filepath.Join(w.dir, "seed"))
	for _, e := range seeds {
		id := strings.TrimSuffix(e.Name(), ".yaml")
		if b := s.Background(id); e.IsDir() || filepath.Ext(e.Name()) != ".yaml" || b != nil && len(b.Seed) > 0 {
			continue
		}
		w.remove(filepath.Join("seed", e.Name()))
	}
	emails, _ := os.ReadDir(filepath.Join(w.dir, "emails"))
	for _, e := range emails {
		if e.IsDir() || filepath.Ext(e.Name()) != ".yaml" || s.Email(strings.TrimSuffix(e.Name(), ".yaml")) != nil {
			continue
		}
		w.remove(filepath.Join("emails", e.Name()))
	}
	w.removeDirIfEmpty("emails")
	// Assets of a served type that the stack no longer lists were deleted;
	// other files kept in assets/ are left alone. A stack whose Assets is
	// nil (not loaded with any) never removes assets.
	if s.Assets == nil {
		return
	}
	filepath.WalkDir(filepath.Join(w.dir, "assets"), func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || AssetType(d.Name()) == "" || strings.HasPrefix(d.Name(), ".") {
			return nil
		}
		if rel, err := filepath.Rel(w.dir, p); err == nil && !s.HasAsset(filepath.ToSlash(rel)) {
			w.remove(rel)
		}
		return nil
	})
}

// pruneParts removes parts/<id>.pat files for parts that are gone or have
// no script.
func (w *writer) pruneParts(base string, parts []*Part) {
	entries, err := os.ReadDir(filepath.Join(w.dir, base, "parts"))
	if err != nil {
		return
	}
	keep := map[string]bool{}
	for _, p := range parts {
		if p.Script != nil {
			keep[p.ID+".pat"] = true
		}
	}
	for _, e := range entries {
		if !e.IsDir() && filepath.Ext(e.Name()) == ".pat" && !keep[e.Name()] {
			w.remove(filepath.Join(base, "parts", e.Name()))
		}
	}
	w.removeDirIfEmpty(filepath.Join(base, "parts"))
}

func (w *writer) remove(rel string) {
	if w.err != nil {
		return
	}
	if err := os.Remove(filepath.Join(w.dir, rel)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		w.err = err
	}
}

// removeDirIfEmpty removes a directory only if nothing is left in it.
func (w *writer) removeDirIfEmpty(rel string) {
	entries, err := os.ReadDir(filepath.Join(w.dir, rel))
	if err == nil && len(entries) == 0 {
		w.remove(rel)
	}
}
