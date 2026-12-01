package stack

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Error is a problem in one file of a stack.
type Error struct {
	File string // path including the stack directory
	Msg  string
}

func (e *Error) Error() string { return e.File + ": " + e.Msg }

// Errors is every problem found while loading a stack.
type Errors []*Error

func (es Errors) Error() string {
	msgs := make([]string, len(es))
	for i, e := range es {
		msgs[i] = e.Error()
	}
	return strings.Join(msgs, "\n")
}

// Load reads and validates the stack in dir. If the stack has problems, it
// returns as much of the stack as could be read together with an Errors
// listing them; other failures (dir not readable) return a plain error.
// YAML errors are reported first: validation runs once every file decodes.
func Load(dir string) (*Stack, error) {
	l := &loader{dir: dir}
	s := l.load()
	if s == nil {
		return nil, l.fatal
	}
	// Validate only once every file has decoded; otherwise a broken file
	// would cause misleading follow-on errors (a card's background "missing").
	if len(l.errs) == 0 {
		l.errs = validate(s)
	}
	if len(l.errs) > 0 {
		sort.SliceStable(l.errs, func(i, j int) bool { return l.errs[i].File < l.errs[j].File })
		return s, l.errs
	}
	return s, nil
}

type loader struct {
	dir   string
	errs  Errors
	fatal error
}

func (l *loader) errorf(rel, format string, args ...any) {
	l.errs = append(l.errs, &Error{File: filepath.Join(l.dir, rel), Msg: fmt.Sprintf(format, args...)})
}

func (l *loader) load() *Stack {
	if info, err := os.Stat(l.dir); err != nil {
		l.fatal = err
		return nil
	} else if !info.IsDir() {
		l.fatal = fmt.Errorf("%s is not a directory", l.dir)
		return nil
	}

	s := &Stack{Dir: l.dir}
	if !l.decode("stack.yaml", s) {
		return s
	}
	s.Script = l.script("stack.pat")

	for _, id := range l.subdirs("backgrounds") {
		b := &Background{ID: id}
		base := filepath.Join("backgrounds", id)
		if l.decode(filepath.Join(base, "background.yaml"), b) {
			b.Script = l.script(filepath.Join(base, "background.pat"))
			l.partScripts(base, b.Parts)
			s.Backgrounds = append(s.Backgrounds, b)
		}
	}
	l.seeds(s)
	for _, id := range l.subdirs("cards") {
		c := &Card{ID: id}
		base := filepath.Join("cards", id)
		if l.decode(filepath.Join(base, "card.yaml"), c) {
			c.Script = l.script(filepath.Join(base, "card.pat"))
			l.partScripts(base, c.Parts)
			s.Cards = append(s.Cards, c)
		}
	}
	l.emails(s)
	l.assets(s)
	return s
}

// emails reads emails/<name>.yaml templates.
func (l *loader) emails(s *Stack) {
	entries, err := os.ReadDir(filepath.Join(l.dir, "emails"))
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			l.errorf("emails", "%v", err)
		}
		return
	}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || filepath.Ext(name) != ".yaml" {
			continue
		}
		t := &Email{Name: strings.TrimSuffix(name, ".yaml")}
		if l.decode(filepath.Join("emails", name), t) {
			s.Emails = append(s.Emails, t)
		}
	}
}

// yamlType matches Go type names in yaml.v3 errors, e.g. "in type stack.Part".
var yamlType = regexp.MustCompile(` in type [\w.*\[\]]+`)

// decode reads a required YAML file strictly into v, reporting unknown keys.
func (l *loader) decode(rel string, v any) bool {
	data, err := os.ReadFile(filepath.Join(l.dir, rel))
	if errors.Is(err, fs.ErrNotExist) {
		l.errorf(rel, "missing")
		return false
	}
	if err != nil {
		l.errorf(rel, "%v", err)
		return false
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(v); err != nil && err != io.EOF {
		var te *yaml.TypeError
		if errors.As(err, &te) {
			for _, msg := range te.Errors {
				l.errorf(rel, "%s", yamlType.ReplaceAllString(msg, ""))
			}
		} else {
			l.errorf(rel, "%s", strings.TrimPrefix(err.Error(), "yaml: "))
		}
		return false
	}
	return true
}

// seeds reads seed/<background-id>.yaml files.
func (l *loader) seeds(s *Stack) {
	entries, err := os.ReadDir(filepath.Join(l.dir, "seed"))
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			l.errorf("seed", "%v", err)
		}
		return
	}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || filepath.Ext(name) != ".yaml" {
			continue
		}
		rel := filepath.Join("seed", name)
		id := strings.TrimSuffix(name, ".yaml")
		b := s.Background(id)
		if b == nil {
			l.errorf(rel, "seed data for unknown background %q", id)
			continue
		}
		l.decode(rel, &b.Seed)
	}
}

// script reads an optional .pat file.
func (l *loader) script(rel string) *Script {
	src, err := os.ReadFile(filepath.Join(l.dir, rel))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		l.errorf(rel, "%v", err)
		return nil
	}
	return &Script{Path: rel, Source: src}
}

// subdirs lists the directories in dir (relative to the stack), sorted.
func (l *loader) subdirs(rel string) []string {
	entries, err := os.ReadDir(filepath.Join(l.dir, rel))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		l.errorf(rel, "%v", err)
		return nil
	}
	var ids []string
	for _, e := range entries {
		if e.IsDir() {
			ids = append(ids, e.Name())
		}
	}
	return ids // os.ReadDir sorts by name
}

// partScripts attaches parts/<id>.pat files to parts, and reports scripts
// that belong to no part.
func (l *loader) partScripts(base string, parts []*Part) {
	byID := map[string]*Part{}
	for _, p := range parts {
		byID[p.ID] = p
	}
	rel := filepath.Join(base, "parts")
	entries, err := os.ReadDir(filepath.Join(l.dir, rel))
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			l.errorf(rel, "%v", err)
		}
		return
	}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || filepath.Ext(name) != ".pat" {
			continue
		}
		id := strings.TrimSuffix(name, ".pat")
		p := byID[id]
		if p == nil {
			l.errorf(filepath.Join(rel, name), "script for unknown part %q", id)
			continue
		}
		p.Script = l.script(filepath.Join(rel, name))
	}
}
