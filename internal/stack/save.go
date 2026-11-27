package stack

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Save writes s to dir in the stack format. Output is deterministic, so
// saving an unchanged stack produces no diff.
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
