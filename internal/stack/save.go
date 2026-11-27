package stack

import (
	"bytes"
	"os"
	"path/filepath"

	"go.yaml.in/yaml/v3"
)

// Save writes s to dir in the stack format. Output is deterministic, so
// saving an unchanged stack produces no diff.
//
// Save only writes; it does not delete files for backgrounds, cards or parts
// that are no longer in s. (Deletion arrives with the editor, M4.)
func Save(s *Stack, dir string) error {
	w := &writer{dir: dir}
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
			w.yaml(filepath.Join("seed", b.ID+".yaml"), b.Seed)
		}
	}
	for _, c := range s.Cards {
		base := filepath.Join("cards", c.ID)
		w.yaml(filepath.Join(base, "card.yaml"), c)
		w.script(filepath.Join(base, "card.pat"), c.Script)
		w.partScripts(base, c.Parts)
	}
	return w.err
}

type writer struct {
	dir string
	err error
}

func (w *writer) write(rel string, data []byte) {
	if w.err != nil {
		return
	}
	path := filepath.Join(w.dir, rel)
	if w.err = os.MkdirAll(filepath.Dir(path), 0o755); w.err != nil {
		return
	}
	w.err = os.WriteFile(path, data, 0o644)
}

func (w *writer) yaml(rel string, v any) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(v); err != nil {
		w.err = err
		return
	}
	if err := enc.Close(); err != nil {
		w.err = err
		return
	}
	w.write(rel, buf.Bytes())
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
