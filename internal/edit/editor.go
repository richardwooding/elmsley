package edit

import (
	"errors"
	"fmt"
	"path/filepath"
	"sync"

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
}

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
	s, err := stack.Load(e.dir)
	if err != nil {
		return Outcome{}, fmt.Errorf("the stack on disk has problems; fix them first: %w", err)
	}
	res, err := Apply(s, op)
	if err != nil {
		return Outcome{}, err
	}
	if err := stack.Save(s, e.dir); err != nil {
		return Outcome{}, fmt.Errorf("saving: %w", err)
	}
	out := Outcome{Result: res, Diagnostics: Diagnose(s)}
	if err := e.rt.Reload(s); err != nil {
		out.ReloadError = err.Error()
	}
	return out, nil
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
	s, err := stack.Load(e.dir)
	if err != nil {
		return Outcome{}, fmt.Errorf("the stack on disk has problems; fix them first: %w", err)
	}
	for i, op := range ops {
		if _, err := Apply(s, op); err != nil {
			return Outcome{}, fmt.Errorf("change %d of %d (%s): %w", i+1, len(ops), op.Op, err)
		}
	}
	if err := stack.Save(s, e.dir); err != nil {
		return Outcome{}, fmt.Errorf("saving: %w", err)
	}
	out := Outcome{Diagnostics: Diagnose(s)}
	if err := e.rt.Reload(s); err != nil {
		out.ReloadError = err.Error()
	}
	return out, nil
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
