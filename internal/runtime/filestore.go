package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/richardwooding/elmsley/internal/patter/interp"
	"github.com/richardwooding/elmsley/internal/stack"
)

// FileStore is a MemStore kept in a JSON file: it starts from the file if
// there is one, otherwise from the stack's seed data, and writes the file
// after every change. Desktop apps from v0.12 and v0.13 kept their records
// this way; apps now use SQLite (internal/data/sqlite) and read a FileStore
// only to bring those records over.
type FileStore struct {
	*MemStore
	path string
}

// OpenFileStore opens the store kept at path for the bound backgrounds of
// s. Records of backgrounds s no longer has, and fields it no longer
// declares, are dropped; fields it has added are empty.
func OpenFileStore(s *stack.Stack, path string) (*FileStore, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return &FileStore{MemStore: NewMemStore(s), path: path}, nil
	}
	if err != nil {
		return nil, err
	}
	var saved map[string][]map[string]any
	if err := json.Unmarshal(data, &saved); err != nil {
		return nil, fmt.Errorf("%s: %v", path, err)
	}
	m := &MemStore{tables: map[string][]*interp.Record{}}
	for _, bg := range s.Backgrounds {
		if !bg.IsBound() {
			continue
		}
		rows, ok := saved[bg.ID]
		if !ok {
			m.tables[bg.ID] = NewMemStore(&stack.Stack{Backgrounds: []*stack.Background{bg}}).tables[bg.ID]
			continue
		}
		for _, row := range rows {
			r := newRecord(bg)
			for _, f := range bg.Fields {
				if v, ok := row[f.Name]; ok {
					r.Set(f.Name, fromYAML(v, f.Type))
				}
			}
			m.tables[bg.ID] = append(m.tables[bg.ID], r)
		}
	}
	return &FileStore{MemStore: m, path: path}, nil
}

func (f *FileStore) Put(ctx context.Context, bg *stack.Background, r *interp.Record) (*interp.Record, error) {
	out, err := f.MemStore.Put(ctx, bg, r)
	if err != nil {
		return nil, err
	}
	return out, f.save()
}

func (f *FileStore) Delete(ctx context.Context, bg *stack.Background, key interp.Value) error {
	if err := f.MemStore.Delete(ctx, bg, key); err != nil {
		return err
	}
	return f.save()
}

// save writes every table to the file, through a temporary file so a crash
// never leaves it half written.
func (f *FileStore) save() error {
	f.mu.Lock()
	out := map[string][]map[string]any{}
	for id, rows := range f.tables {
		list := make([]map[string]any, 0, len(rows))
		for _, r := range rows {
			row := map[string]any{}
			for _, k := range r.Keys() {
				row[k] = toStored(r.Get(k))
			}
			list = append(list, row)
		}
		out[id] = list
	}
	f.mu.Unlock()
	data, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(f.path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(f.path), ".records-*.json")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return os.Rename(tmp.Name(), f.path)
}

// toStored is a field value as JSON that fromYAML reads back to the same
// value: a calendar day as 2006-01-02, an instant in RFC 3339.
func toStored(v interp.Value) any {
	switch v := v.(type) {
	case interp.Empty:
		return nil
	case interp.Text:
		return string(v)
	case interp.Number:
		return float64(v)
	case interp.Bool:
		return bool(v)
	case interp.Date:
		if v.DateOnly {
			return v.T.UTC().Format(time.DateOnly)
		}
		return v.T.Format(time.RFC3339Nano)
	}
	return interp.FormatText(v)
}
