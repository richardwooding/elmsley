package rest

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/richardwooding/elmsley/internal/patter/ast"
	"github.com/richardwooding/elmsley/internal/patter/interp"
	"github.com/richardwooding/elmsley/internal/runtime"
	"github.com/richardwooding/elmsley/internal/stack"
	"github.com/richardwooding/elmsley/internal/workspace"
)

var ctx = context.Background()

type seen struct {
	method, path, query, body, auth, ctype string
}

// echoServer records requests and replies according to the path.
func echoServer(t *testing.T) (*httptest.Server, *[]seen) {
	t.Helper()
	var mu sync.Mutex
	var log []seen
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		log = append(log, seen{r.Method, r.URL.Path, r.URL.RawQuery, string(body), r.Header.Get("Authorization"), r.Header.Get("Content-Type")})
		mu.Unlock()
		switch r.URL.Path {
		case "/api/refunds":
			w.Write([]byte(`{"id": "pay_1", "amount": 12.5, "ok": true, "items": [1, 2]}`))
		case "/api/empty":
			w.WriteHeader(http.StatusNoContent)
		case "/api/fail":
			http.Error(w, `{"error":"card declined"}`, http.StatusPaymentRequired)
		case "/api/notjson":
			w.Write([]byte("<html>"))
		case "/api/huge":
			w.Write([]byte(`"` + strings.Repeat("x", maxBody) + `"`))
		case "/api/slow":
			time.Sleep(200 * time.Millisecond)
			w.Write([]byte(`{}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(ts.Close)
	return ts, &log
}

func client(t *testing.T, url string, timeout time.Duration) *Client {
	t.Helper()
	c, err := New("payments", &workspace.Source{URL: url, Headers: map[string]string{"Authorization": "Bearer tok"}, Timeout: timeout})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestRequest(t *testing.T) {
	ts, log := echoServer(t)
	c := client(t, ts.URL+"/api/", 0)

	v, err := c.Request(ctx, "post", "/refunds", interp.NewRecord().Set("orderId", interp.Number(9)).Set("note", interp.Text("x")))
	if err != nil {
		t.Fatal(err)
	}
	if got := interp.FormatText(v); got != `{"amount":12.5,"id":"pay_1","items":[1,2],"ok":true}` {
		t.Errorf("reply = %s", got)
	}
	got := (*log)[0]
	if got.method != "POST" || got.path != "/api/refunds" || got.body != `{"orderId":9,"note":"x"}` || got.auth != "Bearer tok" || got.ctype != "application/json" {
		t.Errorf("request = %+v", got)
	}

	if _, err := c.Request(ctx, "get", "/refunds?page=2", interp.NewRecord().Set("status", interp.Text("pending")).Set("n", interp.Number(3))); err != nil {
		t.Fatal(err)
	}
	if got := (*log)[1]; got.method != "GET" || got.query != "n=3&page=2&status=pending" || got.body != "" {
		t.Errorf("get = %+v", got)
	}
	if v, err := c.Request(ctx, "delete", "/empty", interp.Empty{}); err != nil || v != (interp.Empty{}) {
		t.Errorf("empty reply: %v %v", v, err)
	}
	if _, err := c.Request(ctx, "put", "/refunds", interp.NewList(interp.Number(1))); err != nil || (*log)[3].body != "[1]" {
		t.Errorf("list body: %v %+v", err, (*log)[3])
	}

	for _, tt := range []struct {
		method, path string
		data         interp.Value
		want         string
	}{
		{"post", "/fail", interp.Empty{}, `payments: POST /fail returned 402 Payment Required: {"error":"card declined"}`},
		{"get", "/missing", interp.Empty{}, "payments: GET /missing returned 404 Not Found: 404 page not found"},
		{"get", "/notjson", interp.Empty{}, "payments: GET /notjson: response is not JSON"},
		{"get", "/huge", interp.Empty{}, "response is larger than 10 MB"},
		{"get", "/refunds", interp.Text("x"), "get data must be a record of query parameters, got text"},
		{"get", "https://evil.example/x", interp.Empty{}, `request paths start with / and are relative to the source`},
		{"get", "refunds", interp.Empty{}, "request paths start with /"},
		{"get", "//evil.example/x", interp.Empty{}, "request paths start with /"},
		{"get", "/../admin", interp.Empty{}, `request paths may not contain ".."`},
		{"get", "/a/./b", interp.Empty{}, `request paths may not contain "."`},
	} {
		if _, err := c.Request(ctx, tt.method, tt.path, tt.data); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s %s: got %v, want %q", tt.method, tt.path, err, tt.want)
		}
	}

	slow := client(t, ts.URL+"/api", 50*time.Millisecond)
	if _, err := slow.Request(ctx, "get", "/slow", interp.Empty{}); err == nil || !strings.Contains(err.Error(), "payments: GET /slow:") {
		t.Errorf("timeout: %v", err)
	}
	if _, err := New("x", &workspace.Source{URL: "ftp://x"}); err == nil {
		t.Error("non-http url should fail")
	}
	if _, err := New("x", &workspace.Source{URL: "https://"}); err == nil {
		t.Error("url without host should fail")
	}
}

// recordAPI is a tiny in-memory REST collection at /api/items.
func recordAPI(t *testing.T) *httptest.Server {
	t.Helper()
	var mu sync.Mutex
	items := map[string]map[string]any{
		"1": {"id": 1, "title": "Pen", "added": "2026-11-01", "extra": "ignored"},
		"2": {"id": 2, "title": "Ink", "added": "2026-11-03"},
	}
	next := 3
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		id := strings.TrimPrefix(strings.TrimPrefix(r.URL.Path, "/api/items"), "/")
		switch {
		case r.Method == "GET" && id == "":
			list := []map[string]any{items["1"], items["2"]}
			if it, ok := items["3"]; ok {
				list = append(list, it)
			}
			json.NewEncoder(w).Encode(list)
		case r.Method == "GET":
			it, ok := items[id]
			if !ok {
				http.NotFound(w, r)
				return
			}
			json.NewEncoder(w).Encode(it)
		case r.Method == "POST":
			var it map[string]any
			json.NewDecoder(r.Body).Decode(&it)
			it["id"] = next
			items["3"] = it
			next++
			json.NewEncoder(w).Encode(it)
		case r.Method == "PUT":
			var it map[string]any
			json.NewDecoder(r.Body).Decode(&it)
			items[id] = it
			json.NewEncoder(w).Encode(it)
		case r.Method == "DELETE":
			if _, ok := items[id]; !ok {
				http.NotFound(w, r)
				return
			}
			delete(items, id)
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	t.Cleanup(ts.Close)
	return ts
}

func TestStore(t *testing.T) {
	ts := recordAPI(t)
	c := client(t, ts.URL+"/api", 0)
	bg := &stack.Background{ID: "items", Source: "shop", Path: "/items", Key: "id", Fields: []*stack.Field{
		{Name: "id", Type: stack.Number}, {Name: "title", Type: stack.Text}, {Name: "added", Type: stack.Date},
	}}

	all, err := c.List(ctx, bg, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := interp.FormatText(all); got != `[{"id":1,"title":"Pen","added":"2026-11-01"},{"id":2,"title":"Ink","added":"2026-11-03"}]` {
		t.Errorf("list = %s", got)
	}
	if all.Elems[0].(*interp.Record).Origin != bg {
		t.Error("records should belong to bg")
	}

	// Conditions are applied in memory.
	q := &interp.Query{Where: &ast.BinaryExpr{Op: ast.OpIs, X: &ast.Ident{Name: "title"}, Y: &ast.StringLit{Value: "Ink"}},
		Limit: interp.Empty{}, Offset: interp.Empty{}, Eval: func(e ast.Expr) (interp.Value, error) { return interp.Text(e.(*ast.StringLit).Value), nil }}
	if rows, err := c.List(ctx, bg, q); err != nil || len(rows.Elems) != 1 {
		t.Errorf("filtered: %v %v", rows, err)
	}

	r, err := c.Get(ctx, bg, interp.Number(2))
	if err != nil || r.Get("title") != interp.Text("Ink") {
		t.Fatalf("get: %v %v", r, err)
	}
	if missing, err := c.Get(ctx, bg, interp.Number(9)); missing != nil || err != nil {
		t.Errorf("missing: %v %v", missing, err)
	}

	r.Set("title", interp.Text("Ink (blue)"))
	if stored, err := c.Put(ctx, bg, r); err != nil || stored.Get("title") != interp.Text("Ink (blue)") {
		t.Errorf("put: %v %v", stored, err)
	}
	n := runtime.EmptyRecord(bg).Set("title", interp.Text("Paper"))
	stored, err := c.Put(ctx, bg, n)
	if err != nil || stored.Get("id") != interp.Number(3) {
		t.Errorf("post: %v %v", stored, err)
	}
	if err := c.Delete(ctx, bg, interp.Number(3)); err != nil {
		t.Error(err)
	}
	if err := c.Delete(ctx, bg, interp.Number(3)); err != nil {
		t.Errorf("deleting twice should be fine: %v", err)
	}

	// The collection must be an array of objects.
	bad := &stack.Background{ID: "bad", Source: "shop", Path: "/missing", Key: "id", Fields: bg.Fields}
	if _, err := c.List(ctx, bad, nil); err == nil {
		t.Error("list of a missing path should fail")
	}
}
