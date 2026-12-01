package edit

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/richardwooding/elmsley/internal/patter/check"
	"github.com/richardwooding/elmsley/internal/runtime"
	"github.com/richardwooding/elmsley/internal/stack"
	"github.com/richardwooding/elmsley/internal/stackcheck"
)

// Editor applies edits to a stack on disk and to the runtime serving it.
// One person edits at a time: Lock must be held to apply edits.
type Editor struct {
	dir string
	rt  *runtime.Runtime

	mu         sync.Mutex
	holder     string // lock holder's session ID; "" when unlocked
	holderName string

	// Undo history, for the session that made the changes.
	historyFor string
	undo, redo []undoable
}

// undoable is one edit: the stack's files before and after it. Undo puts
// back the files exactly as they were, and only if they are still as the
// edit left them.
type undoable struct {
	what          string
	before, after files
}

// files maps the paths of the files the stack format owns, relative to the
// stack's directory, to their contents.
type files map[string]string

// maxHistory is how many edits can be undone.
const maxHistory = 100

// NewEditor returns an editor for the stack in dir, served by rt.
func NewEditor(dir string, rt *runtime.Runtime) *Editor { return &Editor{dir: dir, rt: rt} }

// Dir returns the stack's directory.
func (e *Editor) Dir() string { return e.dir }

// LockedError says someone else is editing.
type LockedError struct{ By string }

func (e *LockedError) Error() string { return e.By + " is editing this stack" }

// Lock makes session id the editor. It is fine to lock again while holding it.
func (e *Editor) Lock(id, name string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.holder != "" && e.holder != id {
		return &LockedError{By: e.holderName}
	}
	e.holder, e.holderName = id, name
	// Undo applies to the editor's own changes; a new editor starts afresh.
	if id != e.historyFor {
		e.historyFor, e.undo, e.redo = id, nil, nil
	}
	return nil
}

// Unlock releases the lock if id holds it.
func (e *Editor) Unlock(id string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.holder == id {
		e.holder, e.holderName = "", ""
	}
}

// HeldBy reports whether session id holds the lock.
func (e *Editor) HeldBy(id string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.holder != "" && e.holder == id
}

// Holder returns who is editing, or "".
func (e *Editor) Holder() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.holderName
}

// Diagnostic is a checker finding, with its path relative to the stack.
type Diagnostic struct {
	File     string `json:"file"`
	Line     int    `json:"line"`
	Col      int    `json:"col"`
	Severity string `json:"severity"`
	Message  string `json:"message"`
}

// Outcome is what an applied edit produced.
type Outcome struct {
	Result      Result       `json:"result"`
	Diagnostics []Diagnostic `json:"diagnostics"`
	// ReloadError is set when the edit was saved but the stack could not be
	// reloaded (a script has a syntax error); the previous version keeps running.
	ReloadError string `json:"reloadError,omitempty"`
	// Undo and Redo describe what undo and redo would now do; empty when
	// there is nothing to undo or redo.
	Undo string `json:"undo,omitempty"`
	Redo string `json:"redo,omitempty"`
	// Undid or Redid describes the change an undo or redo reversed or repeated.
	Undid string `json:"undid,omitempty"`
	Redid string `json:"redid,omitempty"`
}

// ErrNotEditing is returned for an edit by a session without the lock.
var ErrNotEditing = errors.New("start editing first")

// Apply performs an edit for session id: on a fresh copy of the stack from
// disk, so a refused edit changes nothing; then saves and reloads.
func (e *Editor) Apply(id string, op Op) (Outcome, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.holder != id {
		return Outcome{}, ErrNotEditing
	}
	before, s, err := e.load()
	if err != nil {
		return Outcome{}, err
	}
	res, err := Apply(s, op)
	if err != nil {
		return Outcome{}, err
	}
	out, err := e.commit(before, s, Describe(op))
	out.Result = res
	return out, err
}

// load reads the stack's files, to put back on undo, and the stack to change.
func (e *Editor) load() (files, *stack.Stack, error) {
	before, err := readFiles(e.dir)
	if err != nil {
		return nil, nil, err
	}
	s, err := stack.Load(e.dir)
	if err != nil {
		return nil, nil, fmt.Errorf("the stack on disk has problems; fix them first: %w", err)
	}
	return before, s, nil
}

// commit saves and reloads an edited stack, and records the change for undo.
func (e *Editor) commit(before files, s *stack.Stack, what string) (Outcome, error) {
	if err := stack.Save(s, e.dir); err != nil {
		return Outcome{}, fmt.Errorf("saving: %w", err)
	}
	out := e.serve(s)
	if after, err := readFiles(e.dir); err != nil {
		e.undo = nil
	} else {
		e.undo = append(e.undo, undoable{what: what, before: before, after: after})
		if len(e.undo) > maxHistory {
			e.undo = e.undo[len(e.undo)-maxHistory:]
		}
	}
	e.redo = nil
	out.Undo, out.Redo = e.history()
	return out, nil
}

// serve reloads the runtime with a saved stack.
func (e *Editor) serve(s *stack.Stack) Outcome {
	out := Outcome{Diagnostics: Diagnose(s)}
	if err := e.rt.Reload(s); err != nil {
		out.ReloadError = err.Error()
	}
	return out
}

func (e *Editor) history() (undo, redo string) {
	if n := len(e.undo); n > 0 {
		undo = e.undo[n-1].what
	}
	if n := len(e.redo); n > 0 {
		redo = e.redo[n-1].what
	}
	return undo, redo
}

// History describes what undo and redo would do for session id.
func (e *Editor) History(id string) (undo, redo string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if id != e.historyFor {
		return "", ""
	}
	return e.history()
}

// Undo reverses session id's most recent edit.
func (e *Editor) Undo(id string) (Outcome, error) { return e.step(id, true) }

// Redo repeats the edit most recently undone.
func (e *Editor) Redo(id string) (Outcome, error) { return e.step(id, false) }

func (e *Editor) step(id string, undo bool) (Outcome, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.holder != id {
		return Outcome{}, ErrNotEditing
	}
	from, to := &e.undo, &e.redo
	if !undo {
		from, to = to, from
	}
	if len(*from) == 0 {
		if undo {
			return Outcome{}, errors.New("there is nothing to undo")
		}
		return Outcome{}, errors.New("there is nothing to redo")
	}
	c := (*from)[len(*from)-1]
	expect, restore := c.after, c.before
	if !undo {
		expect, restore = c.before, c.after
	}
	if now, err := readFiles(e.dir); err != nil || !maps.Equal(now, expect) {
		e.undo, e.redo = nil, nil
		return Outcome{}, errors.New("the stack's files have changed since that edit, so it can no longer be undone or redone")
	}
	if err := writeFiles(e.dir, expect, restore); err != nil {
		e.undo, e.redo = nil, nil
		return Outcome{}, fmt.Errorf("restoring files: %w", err)
	}
	s, err := stack.Load(e.dir)
	if err != nil {
		e.undo, e.redo = nil, nil
		return Outcome{}, err
	}
	out := e.serve(s)
	*from = (*from)[:len(*from)-1]
	*to = append(*to, c)
	if undo {
		out.Undid = c.what
	} else {
		out.Redid = c.what
	}
	out.Undo, out.Redo = e.history()
	return out, nil
}

// ownedRoots are where the files the stack format owns live. assets/ holds
// pictures, so undo can put back an upload or a deletion.
var ownedRoots = []string{"stack.yaml", "stack.pat", "backgrounds", "cards", "seed", "emails", "assets"}

// contents remembers files read before, by path, size and modification
// time, so the snapshots kept for undo share one copy of each picture
// rather than reading and holding it again for every edit.
var contents = struct {
	sync.Mutex
	m map[string]cached
}{m: map[string]cached{}}

type cached struct {
	size int64
	mod  time.Time
	data string
}

// readFile reads a file, from contents when it is unchanged.
func readFile(path string, d fs.DirEntry) (string, error) {
	info, err := d.Info()
	if err != nil {
		return "", err
	}
	contents.Lock()
	c, ok := contents.m[path]
	contents.Unlock()
	if ok && c.size == info.Size() && c.mod.Equal(info.ModTime()) {
		return c.data, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	contents.Lock()
	contents.m[path] = cached{info.Size(), info.ModTime(), string(data)}
	contents.Unlock()
	return string(data), nil
}

// readFiles reads the files the stack format owns in dir.
func readFiles(dir string) (files, error) {
	out := files{}
	for _, root := range ownedRoots {
		err := filepath.WalkDir(filepath.Join(dir, root), func(path string, d fs.DirEntry, err error) error {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			if err != nil || d.IsDir() {
				return err
			}
			if root == "assets" && stack.AssetType(d.Name()) == "" {
				return nil // notes kept beside the pictures are not the format's
			}
			data, err := readFile(path, d)
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(dir, path)
			out[rel] = data
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// writeFiles changes dir's files from now to want: it writes the files that
// differ, removes those want lacks, and then any directories left empty.
func writeFiles(dir string, now, want files) error {
	for rel, data := range want {
		if old, ok := now[rel]; ok && old == data {
			continue
		}
		path := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
			return err
		}
	}
	var dirs []string
	for rel := range now {
		if _, ok := want[rel]; ok {
			continue
		}
		if err := os.Remove(filepath.Join(dir, rel)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		for d := filepath.Dir(rel); d != "."; d = filepath.Dir(d) {
			dirs = append(dirs, d)
		}
	}
	// Deepest first, so a parent is empty once its children are gone.
	slices.SortFunc(dirs, func(a, b string) int { return len(b) - len(a) })
	for _, d := range dirs {
		os.Remove(filepath.Join(dir, d)) // fails, harmlessly, if not empty
	}
	return nil
}

// Check returns the checker's findings for the stack as it is on disk.
func (e *Editor) Check() ([]Diagnostic, error) {
	s, err := stack.Load(e.dir)
	if err != nil {
		return nil, err
	}
	return Diagnose(s), nil
}

// ApplyAll performs several edits as one: all of them apply and save
// together, or none do. It is how a reviewed AI proposal is applied.
func (e *Editor) ApplyAll(id string, ops []Op) (Outcome, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.holder != id {
		return Outcome{}, ErrNotEditing
	}
	before, s, err := e.load()
	if err != nil {
		return Outcome{}, err
	}
	for i, op := range ops {
		if _, err := Apply(s, op); err != nil {
			return Outcome{}, fmt.Errorf("change %d of %d (%s): %w", i+1, len(ops), op.Op, err)
		}
	}
	what := fmt.Sprintf("%d changes", len(ops))
	if len(ops) == 1 {
		what = Describe(ops[0])
	}
	return e.commit(before, s, what)
}

// Diagnose runs the checker over a stack held in memory, with paths
// relative to s.Dir.
func Diagnose(s *stack.Stack) []Diagnostic {
	out := []Diagnostic{}
	for _, d := range stackcheck.Stack(s) {
		rel, err := filepath.Rel(s.Dir, d.File)
		if err != nil {
			rel = d.File
		}
		sev := "error"
		if d.Severity == check.Warning {
			sev = "warning"
		}
		out = append(out, Diagnostic{File: filepath.ToSlash(rel), Line: d.Pos.Line, Col: d.Pos.Col, Severity: sev, Message: d.Msg})
	}
	return out
}

// Script returns the source of the script an op names (as for setScript),
// and its path; empty if it has none yet.
func (e *Editor) Script(op Op) (text, path string, err error) {
	s, err := stack.Load(e.dir)
	if err != nil {
		return "", "", err
	}
	slot, path, err := scriptSlot(s, op)
	if err != nil {
		return "", "", err
	}
	if *slot == nil {
		return "", path, nil
	}
	return string((*slot).Source), path, nil
}
