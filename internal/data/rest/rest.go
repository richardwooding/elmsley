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
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/richardwooding/elmsley/internal/patter/ast"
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
	v, _, err := c.do(ctx, method, path, data)
	return v, err
}

// do is Request, also returning the reply's headers.
func (c *Client) do(ctx context.Context, method, path string, data interp.Value) (interp.Value, http.Header, error) {
	u, err := c.resolve(path)
	if err != nil {
		return nil, nil, err
	}
	method = strings.ToUpper(method)
	var body io.Reader
	_, noData := data.(interp.Empty)
	switch {
	case noData || data == nil:
	case method == http.MethodGet || method == http.MethodDelete:
		r, ok := data.(*interp.Record)
		if !ok {
			return nil, nil, fmt.Errorf("%s: %s data must be a record of query parameters, got %s", c.Name, strings.ToLower(method), data.TypeName())
		}
		q := u.Query()
		for _, k := range r.Keys() {
			q.Set(k, interp.FormatText(r.Get(k)))
		}
		u.RawQuery = q.Encode()
	default:
		b, err := json.Marshal(interp.JSONValue(data))
		if err != nil {
			return nil, nil, err
		}
		body = bytes.NewReader(b)
	}

	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return nil, nil, err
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
		return nil, nil, fmt.Errorf("%s: %s %s: %w", c.Name, method, path, unwrapURLError(err))
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %s %s: %w", c.Name, method, path, err)
	}
	if len(raw) > maxBody {
		return nil, nil, fmt.Errorf("%s: %s %s: response is larger than %d MB", c.Name, method, path, maxBody>>20)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, nil, &StatusError{Source: c.Name, Method: method, Path: path, Status: resp.StatusCode, Body: snippet(raw)}
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return interp.Empty{}, resp.Header, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, nil, fmt.Errorf("%s: %s %s: response is not JSON", c.Name, method, path)
	}
	return interp.FromJSON(v), resp.Header, nil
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

// List fetches bg.Path, page by page as bg.REST says, and applies q in
// memory. Conditions on fields the API filters by are also sent as query
// parameters, to fetch less; applying the whole of q afterwards keeps the
// results the same as other stores'.
func (c *Client) List(ctx context.Context, bg *stack.Background, q *interp.Query) (*interp.List, error) {
	opts := bg.REST
	if opts == nil {
		opts = &stack.RESTOptions{}
	}
	params, err := filterParams(bg, opts, q)
	if err != nil {
		return nil, err
	}
	maxPages := opts.MaxPages
	if maxPages == 0 {
		maxPages = 100
	}
	if opts.Paging == "page" {
		params.Set(or(opts.PageParam, "page"), "1")
		if opts.PageSize > 0 {
			params.Set(or(opts.PageSizeParam, "page_size"), strconv.Itoa(opts.PageSize))
		}
	}
	path := withQuery(bg.Path, params)
	var rows []*interp.Record
	for page := 1; ; page++ {
		if page > maxPages {
			return nil, fmt.Errorf("%s: GET %s returned more than %d pages; raise max_pages in the background's rest settings, or filter more", c.Name, bg.Path, maxPages)
		}
		v, header, err := c.do(ctx, http.MethodGet, path, interp.Empty{})
		if err != nil {
			return nil, err
		}
		items, err := pick(v, opts.Items)
		if err != nil {
			return nil, fmt.Errorf("%s: GET %s: %w", c.Name, bg.Path, err)
		}
		arr, ok := items.(*interp.List)
		if !ok {
			where := "a JSON array"
			if opts.Items != "" {
				where = fmt.Sprintf("a JSON array at %q", opts.Items)
			}
			return nil, fmt.Errorf("%s: GET %s should return %s, got %s", c.Name, bg.Path, where, items.TypeName())
		}
		for _, e := range arr.Elems {
			r, err := record(bg, e)
			if err != nil {
				return nil, fmt.Errorf("%s: GET %s: %w", c.Name, bg.Path, err)
			}
			rows = append(rows, r)
		}

		next := ""
		switch opts.Paging {
		case "link":
			if next, err = c.nextLink(path, header.Get("Link")); err != nil {
				return nil, err
			}
		case "cursor":
			cur, _ := pick(v, opts.Cursor)
			switch cur.(type) {
			case nil, interp.Empty:
			default:
				if t := interp.FormatText(cur); t != "" {
					params.Set(or(opts.CursorParam, "cursor"), t)
					next = withQuery(bg.Path, params)
				}
			}
		case "page":
			if len(arr.Elems) > 0 && (opts.PageSize == 0 || len(arr.Elems) >= opts.PageSize) {
				params.Set(or(opts.PageParam, "page"), strconv.Itoa(page+1))
				next = withQuery(bg.Path, params)
			}
		}
		if next == "" {
			break
		}
		path = next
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

// filterParams turns the conditions of q that the API can apply into query
// parameters: `field is value` terms of a top-level `and`, for fields in
// opts.Filters, where value is a literal or a plain script value (nothing
// that could have side effects, as q is evaluated again in memory).
func filterParams(bg *stack.Background, opts *stack.RESTOptions, q *interp.Query) (url.Values, error) {
	params := url.Values{}
	if q == nil || q.Where == nil || len(opts.Filters) == 0 {
		return params, nil
	}
	var terms []ast.Expr
	var flatten func(ast.Expr)
	flatten = func(x ast.Expr) {
		switch x := x.(type) {
		case *ast.ParenExpr:
			flatten(x.X)
		case *ast.BinaryExpr:
			if x.Op == ast.OpAnd {
				flatten(x.X)
				flatten(x.Y)
				return
			}
			terms = append(terms, x)
		}
	}
	flatten(q.Where)
	for _, t := range terms {
		b := t.(*ast.BinaryExpr)
		id, ok := b.X.(*ast.Ident)
		if b.Op != ast.OpIs || !ok || !slices.Contains(opts.Filters, id.Name) || runtime.MentionsField(b.Y, bg) || !plainValue(b.Y) {
			continue
		}
		v, err := q.Eval(b.Y)
		if err != nil {
			return nil, err
		}
		switch v.(type) {
		case interp.Text, interp.Number, interp.Bool:
			params.Set(id.Name, interp.FormatText(v))
		}
	}
	return params, nil
}

// plainValue reports whether x is a literal, a variable, a built-in like
// `the user`, or a field of one of those.
func plainValue(x ast.Expr) bool {
	switch x := x.(type) {
	case *ast.StringLit, *ast.NumberLit, *ast.BoolLit, *ast.Ident, *ast.BuiltIn:
		return true
	case *ast.ParenExpr:
		return plainValue(x.X)
	case *ast.SelectorExpr:
		return plainValue(x.X)
	}
	return false
}

// pick follows a dotted path ("data", "meta.next") into a reply; "" is the
// reply itself, and a missing step is empty.
func pick(v interp.Value, path string) (interp.Value, error) {
	if path == "" {
		return v, nil
	}
	for _, step := range strings.Split(path, ".") {
		r, ok := v.(*interp.Record)
		if !ok {
			return nil, fmt.Errorf("expected a JSON object with %q, got %s", step, v.TypeName())
		}
		v = r.Get(step)
	}
	return v, nil
}

// nextLink finds the rel="next" URL in a Link header and turns it into a
// path relative to the source; "" if there is none. A link outside the
// source's base URL is refused, as a script's paths would be.
func (c *Client) nextLink(current, header string) (string, error) {
	for _, part := range strings.Split(header, ",") {
		target, attrs, ok := strings.Cut(strings.TrimSpace(part), ";")
		if !ok || !strings.HasPrefix(target, "<") || !strings.HasSuffix(target, ">") {
			continue
		}
		next := false
		for _, a := range strings.Split(attrs, ";") {
			k, v, _ := strings.Cut(strings.TrimSpace(a), "=")
			if strings.EqualFold(k, "rel") && slices.Contains(strings.Fields(strings.ToLower(strings.Trim(v, `"`))), "next") {
				next = true
			}
		}
		if !next {
			continue
		}
		cur, _ := c.resolve(current)
		u, err := cur.Parse(target[1 : len(target)-1])
		if err != nil {
			return "", fmt.Errorf("%s: bad next link %q", c.Name, target)
		}
		if u.Scheme != c.base.Scheme || u.Host != c.base.Host || !strings.HasPrefix(u.Path, c.base.Path+"/") {
			return "", fmt.Errorf("%s: the next page link %s is outside the source's URL", c.Name, u)
		}
		return withQuery(strings.TrimPrefix(u.Path, c.base.Path), u.Query()), nil
	}
	return "", nil
}

// withQuery adds query parameters to a path.
func withQuery(path string, params url.Values) string {
	if len(params) == 0 {
		return path
	}
	return path + "?" + params.Encode()
}

func or(s, def string) string {
	if s == "" {
		return def
	}
	return s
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
