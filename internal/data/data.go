// Package data connects a stack to its live data sources, described by a
// workspace, and routes each background's records to the right one.
package data

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/richardwooding/elmsley/internal/data/postgres"
	"github.com/richardwooding/elmsley/internal/data/rest"
	"github.com/richardwooding/elmsley/internal/data/sqlite"
	"github.com/richardwooding/elmsley/internal/patter/interp"
	"github.com/richardwooding/elmsley/internal/runtime"
	"github.com/richardwooding/elmsley/internal/stack"
	"github.com/richardwooding/elmsley/internal/workspace"
)

// Connections are a stack's open data sources. They implement
// runtime.Store and runtime.Sources.
type Connections struct {
	stores map[string]runtime.Store // by source name
	pg     map[string]*postgres.DB
	lite   map[string]*sqlite.DB // sources sharing a file share a handle
	rest   map[string]*rest.Client
	files  map[string]*sqlite.DB // by path
}

var (
	_ runtime.Store   = (*Connections)(nil)
	_ runtime.Sources = (*Connections)(nil)
)

// Connect opens every source s declares, using the details in ws. It fails
// if any source is missing from the workspace or cannot be reached.
func Connect(ctx context.Context, s *stack.Stack, ws *workspace.Workspace) (*Connections, error) {
	c := &Connections{stores: map[string]runtime.Store{}, pg: map[string]*postgres.DB{}, lite: map[string]*sqlite.DB{}, rest: map[string]*rest.Client{}, files: map[string]*sqlite.DB{}}
	names := make([]string, 0, len(s.Sources))
	for name := range s.Sources {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if s.Sources[name].Kind == stack.SQLite {
			// A local file: the workspace may name one, but need not.
			path := LocalPath(s.Dir)
			if src := ws.Sources[name]; src != nil && src.Path != "" {
				path = src.Path
				if !filepath.IsAbs(path) {
					path = filepath.Join(filepath.Dir(ws.Path), path)
				}
			}
			db := c.files[path]
			if db == nil {
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					c.Close()
					return nil, err
				}
				var err error
				if db, err = sqlite.Open(path); err != nil {
					c.Close()
					return nil, err
				}
				c.files[path] = db
			}
			c.lite[name], c.stores[name] = db, db
			continue
		}
		src, err := ws.Source(name)
		if err != nil {
			c.Close()
			return nil, err
		}
		if src.URL == "" {
			c.Close()
			return nil, fmt.Errorf("source %q: a %s source needs a url (path is for sqlite sources)", name, s.Sources[name].Kind)
		}
		switch s.Sources[name].Kind {
		case stack.Postgres:
			db, err := postgres.Open(ctx, name, src.URL)
			if err != nil {
				c.Close()
				return nil, err
			}
			c.pg[name], c.stores[name] = db, db
		case stack.REST:
			cl, err := rest.New(name, src)
			if err != nil {
				c.Close()
				return nil, err
			}
			c.rest[name], c.stores[name] = cl, cl
		}
	}
	return c, nil
}

// Close closes all database connections.
func (c *Connections) Close() {
	for _, db := range c.pg {
		db.Close()
	}
	for _, db := range c.files {
		db.Close()
	}
}

// LocalPath is where a stack in dir keeps its local data: sqlite sources
// without a path of their own, and every background when the stack runs on
// its seed data.
func LocalPath(dir string) string { return filepath.Join(dir, ".elmsley", "data.db") }

func (c *Connections) store(bg *stack.Background) (runtime.Store, error) {
	if st := c.stores[bg.Source]; st != nil {
		return st, nil
	}
	return nil, fmt.Errorf("background %s: source %q is not connected", bg.ID, bg.Source)
}

func (c *Connections) List(ctx context.Context, bg *stack.Background, q *interp.Query) (*interp.List, error) {
	st, err := c.store(bg)
	if err != nil {
		return nil, err
	}
	return st.List(ctx, bg, q)
}

func (c *Connections) Get(ctx context.Context, bg *stack.Background, key interp.Value) (*interp.Record, error) {
	st, err := c.store(bg)
	if err != nil {
		return nil, err
	}
	return st.Get(ctx, bg, key)
}

func (c *Connections) Put(ctx context.Context, bg *stack.Background, r *interp.Record) (*interp.Record, error) {
	st, err := c.store(bg)
	if err != nil {
		return nil, err
	}
	return st.Put(ctx, bg, r)
}

func (c *Connections) Delete(ctx context.Context, bg *stack.Background, key interp.Value) error {
	st, err := c.store(bg)
	if err != nil {
		return err
	}
	return st.Delete(ctx, bg, key)
}

// SchemaProblem is a mismatch between a background and its table.
type SchemaProblem struct {
	Background string // the background's ID
	Warning    bool
	Msg        string
}

// CheckSchemas compares every background bound to a postgres source with its
// table. REST sources have no schema to compare, and SQLite tables are made
// to fit.
func (c *Connections) CheckSchemas(ctx context.Context, s *stack.Stack) ([]SchemaProblem, error) {
	var out []SchemaProblem
	for _, bg := range s.Backgrounds {
		db := c.pg[bg.Source]
		if db == nil {
			continue
		}
		problems, err := db.CheckSchema(ctx, bg)
		if err != nil {
			return nil, fmt.Errorf("checking background %s: %w", bg.ID, err)
		}
		for _, p := range problems {
			out = append(out, SchemaProblem{Background: bg.ID, Warning: p.Warning, Msg: p.Msg})
		}
	}
	return out, nil
}

// ErrWrongKind is returned for `sql` on a rest source or `request` on a
// postgres one (the checker reports these before a script runs).
var ErrWrongKind = errors.New("wrong kind of source")

func (c *Connections) SQL(ctx context.Context, source, query string, args []interp.Value) (*interp.List, error) {
	if db := c.pg[source]; db != nil {
		return db.SQL(ctx, query, args)
	}
	if db := c.lite[source]; db != nil {
		return db.SQL(ctx, query, args)
	}
	return nil, fmt.Errorf("sql: %q is not a connected postgres or sqlite source: %w", source, ErrWrongKind)
}

func (c *Connections) Request(ctx context.Context, source, method, path string, data interp.Value) (interp.Value, error) {
	cl := c.rest[source]
	if cl == nil {
		return nil, fmt.Errorf("request: %q is not a connected rest source: %w", source, ErrWrongKind)
	}
	return cl.Request(ctx, method, path, data)
}
