// Package rest connects stacks to JSON HTTP APIs: it runs `request … from
// "source"`, and stores the records of backgrounds bound to a rest source.
//
// Paths are relative to the source's base URL; absolute URLs and ".."
// segments are refused, so a script can only reach the API its source names.
package rest

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/richardwooding/elmsley/internal/patter/interp"
	"github.com/richardwooding/elmsley/internal/runtime"
	"github.com/richardwooding/elmsley/internal/stack"
	"github.com/richardwooding/elmsley/internal/workspace"
)

// maxBody limits how much of a response is read.
const maxBody = 10 << 20

// DefaultTimeout applies when the workspace sets none.
const DefaultTimeout = 30 * time.Second

// Client is one rest source.
type Client struct {
	Name    string
	base    *url.URL
	headers map[string]string
	http    *http.Client
}

// New returns a client for a workspace source.
func New(name string, src *workspace.Source) (*Client, error) {
	base, err := url.Parse(src.URL)
	if err != nil || (base.Scheme != "http" && base.Scheme != "https") || base.Host == "" {
		return nil, fmt.Errorf("source %q: url must be an http or https URL", name)
	}
	base.Path = strings.TrimSuffix(base.Path, "/")
	timeout := src.Timeout
	if timeout == 0 {
		timeout = DefaultTimeout
	}
	return &Client{Name: name, base: base, headers: src.Headers, http: &http.Client{Timeout: timeout}}, nil
}

// resolve joins a script's path onto the base URL.
func (c *Client) resolve(path string) (*url.URL, error) {
	if !strings.HasPrefix(path, "/") || strings.Contains(path, "://") || strings.HasPrefix(path, "//") {
		return nil, fmt.Errorf("%s: request paths start with / and are relative to the source, got %q", c.Name, path)
	}
	p, q, _ := strings.Cut(path, "?")
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." || seg == "." {
			return nil, fmt.Errorf("%s: request paths may not contain %q", c.Name, seg)
		}
	}
	u := *c.base
	u.Path = c.base.Path + p
	u.RawQuery = q
	return &u, nil
}

// Request sends one request. For get and delete, data (a record) becomes
// query parameters; for other methods it is the JSON body. The JSON reply
// is returned as a Patter value; an empty reply is empty.
func (c *Client) Request(ctx context.Context, method, path string, data interp.Value) (interp.Value, error) {
	u, err := c.resolve(path)
	if err != nil {
		return nil, err
	}
	method = strings.ToUpper(method)
	var body io.Reader
	_, noData := data.(interp.Empty)
	switch {
	case noData || data == nil:
	case method == http.MethodGet || method == http.MethodDelete:
		r, ok := data.(*interp.Record)
		if !ok {
			return nil, fmt.Errorf("%s: %s data must be a record of query parameters, got %s", c.Name, strings.ToLower(method), data.TypeName())
		}
		q := u.Query()
		for _, k := range r.Keys() {
			q.Set(k, interp.FormatText(r.Get(k)))
		}
		u.RawQuery = q.Encode()
	default:
		b, err := json.Marshal(interp.JSONValue(data))
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(b)
	}

	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range c.headers {
		req.Header.Set(k, v)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s: %s %s: %w", c.Name, method, path, unwrapURLError(err))
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return nil, fmt.Errorf("%s: %s %s: %w", c.Name, method, path, err)
	}
	if len(raw) > maxBody {
		return nil, fmt.Errorf("%s: %s %s: response is larger than %d MB", c.Name, method, path, maxBody>>20)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, &StatusError{Source: c.Name, Method: method, Path: path, Status: resp.StatusCode, Body: snippet(raw)}
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return interp.Empty{}, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, fmt.Errorf("%s: %s %s: response is not JSON", c.Name, method, path)
	}
	return interp.FromJSON(v), nil
}

// StatusError is a reply outside 200–299.
type StatusError struct {
	Source, Method, Path string
	Status               int
	Body                 string
}

func (e *StatusError) Error() string {
	msg := fmt.Sprintf("%s: %s %s returned %d %s", e.Source, e.Method, e.Path, e.Status, http.StatusText(e.Status))
	if e.Body != "" {
		msg += ": " + e.Body
	}
	return msg
}

func snippet(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > 200 {
		s = s[:200] + "…"
	}
	return s
}

// unwrapURLError drops net/http's "Get \"url\":" prefix, which repeats what
// the message already says.
func unwrapURLError(err error) error {
	if ue, ok := err.(*url.Error); ok {
		return ue.Err
	}
	return err
}

// ---------------------------------------------------------------------------
// Records of backgrounds bound to a rest source

// keyPath is bg.Path/<key>.
func keyPath(bg *stack.Background, key interp.Value) string {
	return strings.TrimSuffix(bg.Path, "/") + "/" + url.PathEscape(interp.FormatText(key))
}

// record converts a JSON object to a record of bg, keeping only its fields.
func record(bg *stack.Background, v interp.Value) (*interp.Record, error) {
	obj, ok := v.(*interp.Record)
	if !ok {
		return nil, fmt.Errorf("expected a JSON object for a %s record, got %s", bg.ID, v.TypeName())
	}
	r := runtime.EmptyRecord(bg)
	for _, f := range bg.Fields {
		val := obj.Get(f.Name)
		if t, isText := val.(interp.Text); isText && f.Type == stack.Date {
			val = runtime.FieldValue(string(t), stack.Date)
		}
		r.Set(f.Name, val)
	}
	return r, nil
}

// List fetches bg.Path, expecting a JSON array of objects, and applies q in
// memory.
func (c *Client) List(ctx context.Context, bg *stack.Background, q *interp.Query) (*interp.List, error) {
	v, err := c.Request(ctx, http.MethodGet, bg.Path, interp.Empty{})
	if err != nil {
		return nil, err
	}
	arr, ok := v.(*interp.List)
	if !ok {
		return nil, fmt.Errorf("%s: GET %s should return a JSON array, got %s", c.Name, bg.Path, v.TypeName())
	}
	rows := make([]*interp.Record, 0, len(arr.Elems))
	for _, e := range arr.Elems {
		r, err := record(bg, e)
		if err != nil {
			return nil, fmt.Errorf("%s: GET %s: %w", c.Name, bg.Path, err)
		}
		rows = append(rows, r)
	}
	rows, err = runtime.FilterRecords(rows, bg, q)
	if err != nil {
		return nil, err
	}
	out := &interp.List{Elems: make([]interp.Value, len(rows))}
	for i, r := range rows {
		out.Elems[i] = r
	}
	return out, nil
}

// Get fetches bg.Path/<key>; a 404 means there is no such record.
func (c *Client) Get(ctx context.Context, bg *stack.Background, key interp.Value) (*interp.Record, error) {
	v, err := c.Request(ctx, http.MethodGet, keyPath(bg, key), interp.Empty{})
	if se, ok := err.(*StatusError); ok && se.Status == http.StatusNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return record(bg, v)
}

// Put creates a record with POST bg.Path when its key is empty, and
// otherwise replaces it with PUT bg.Path/<key>. The API's reply is the
// stored record.
func (c *Client) Put(ctx context.Context, bg *stack.Background, r *interp.Record) (*interp.Record, error) {
	body := interp.NewRecord()
	for _, f := range bg.Fields {
		body.Set(f.Name, r.Get(f.Name))
	}
	key := r.Get(bg.Key)
	var v interp.Value
	var err error
	if _, isNew := key.(interp.Empty); isNew {
		v, err = c.Request(ctx, http.MethodPost, bg.Path, body)
	} else {
		v, err = c.Request(ctx, http.MethodPut, keyPath(bg, key), body)
	}
	if err != nil {
		return nil, err
	}
	if _, isEmpty := v.(interp.Empty); isEmpty {
		return nil, fmt.Errorf("%s: saving a %s record should return the stored record", c.Name, bg.ID)
	}
	return record(bg, v)
}

// Delete sends DELETE bg.Path/<key>. A 404 is not an error.
func (c *Client) Delete(ctx context.Context, bg *stack.Background, key interp.Value) error {
	_, err := c.Request(ctx, http.MethodDelete, keyPath(bg, key), interp.Empty{})
	if se, ok := err.(*StatusError); ok && se.Status == http.StatusNotFound {
		return nil
	}
	return err
}
