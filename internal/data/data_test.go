package data

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/richardwooding/elmsley/internal/email"
	"github.com/richardwooding/elmsley/internal/patter/interp"
	"github.com/richardwooding/elmsley/internal/runtime"
	"github.com/richardwooding/elmsley/internal/stack"
	"github.com/richardwooding/elmsley/internal/workspace"
)

var ctx = context.Background()

func loadExample(t *testing.T) *stack.Stack {
	t.Helper()
	s, err := stack.Load("../../examples/refunds")
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestConnectErrors(t *testing.T) {
	s := loadExample(t)
	tests := []struct {
		name string
		ws   map[string]*workspace.Source
		want string
	}{
		{"source missing from workspace", map[string]*workspace.Source{"payments": {URL: "https://x.example"}},
			`source "billing-db": not defined in the workspace`},
		{"database unreachable", map[string]*workspace.Source{"billing-db": {URL: "postgres://u:p@127.0.0.1:1/db?connect_timeout=2"}, "payments": {URL: "https://x.example"}},
			`source "billing-db":`},
		{"bad database url", map[string]*workspace.Source{"billing-db": {URL: "::not a url"}, "payments": {URL: "https://x.example"}},
			`source "billing-db":`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Connect(ctx, s, &workspace.Workspace{Path: "elmsley.yaml", Sources: tt.ws})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("got %v, want %q", err, tt.want)
			}
		})
	}

	// A bad rest URL is caught once the database has connected.
	if url := os.Getenv("ELMSLEY_TEST_POSTGRES"); url != "" {
		_, err := Connect(ctx, s, &workspace.Workspace{Sources: map[string]*workspace.Source{"billing-db": {URL: url}, "payments": {URL: "ftp://x"}}})
		if err == nil || !strings.Contains(err.Error(), "url must be an http or https URL") {
			t.Errorf("bad rest url: %v", err)
		}
	}
}

func TestWrongKinds(t *testing.T) {
	c := &Connections{stores: map[string]runtime.Store{}}
	if _, err := c.SQL(ctx, "payments", "select 1", nil); err == nil {
		t.Error("sql on a non-postgres source should fail")
	}
	if _, err := c.Request(ctx, "billing-db", "get", "/", interp.Empty{}); err == nil {
		t.Error("request on a non-rest source should fail")
	}
	bg := &stack.Background{ID: "b", Source: "nowhere"}
	if _, err := c.List(ctx, bg, nil); err == nil || !strings.Contains(err.Error(), "not connected") {
		t.Errorf("list: %v", err)
	}
	if _, err := c.Get(ctx, bg, interp.Number(1)); err == nil {
		t.Error("get should fail")
	}
	if _, err := c.Put(ctx, bg, interp.NewRecord()); err == nil {
		t.Error("put should fail")
	}
	if err := c.Delete(ctx, bg, interp.Number(1)); err == nil {
		t.Error("delete should fail")
	}
}

type client struct{ notes []string }

func (c *client) Notify(_ context.Context, msg string) error {
	c.notes = append(c.notes, msg)
	return nil
}
func (c *client) Ask(context.Context, string) (string, bool, error) {
	return "", false, nil
}
func (c *client) Confirm(context.Context, string) (bool, error) { return true, nil }

// TestLiveRefund runs the refunds example against a real Postgres database
// and a fake payments API: approving a refund pays it and saves the record.
func TestLiveRefund(t *testing.T) {
	url := os.Getenv("ELMSLEY_TEST_POSTGRES")
	if url == "" {
		t.Skip("set ELMSLEY_TEST_POSTGRES to run against a real database")
	}
	schema, err := os.ReadFile("../../examples/refunds/schema.sql")
	if err != nil {
		t.Fatal(err)
	}
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, string(schema)); err != nil {
		t.Fatal(err)
	}
	conn.Close(ctx)

	var paid []map[string]any
	payments := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/v1/refunds" || r.Header.Get("Authorization") != "Bearer tok" {
			http.Error(w, "unexpected request", http.StatusBadRequest)
			return
		}
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		paid = append(paid, body)
		w.Write([]byte(`{"id":"pay_777","status":"paid"}`))
	}))
	defer payments.Close()

	wsFile := t.TempDir() + "/elmsley.yaml"
	os.WriteFile(wsFile, []byte("sources:\n  billing-db:\n    url: ${TEST_DB}\n  payments:\n    url: ${TEST_PAY}/v1\n    headers:\n      Authorization: Bearer ${TEST_TOKEN}\n"), 0o600)
	ws, err := workspace.Load(wsFile, "", func(k string) (string, bool) {
		v, ok := map[string]string{"TEST_DB": url, "TEST_PAY": payments.URL, "TEST_TOKEN": "tok"}[k]
		return v, ok
	})
	if err != nil {
		t.Fatal(err)
	}

	s := loadExample(t)
	conns, err := Connect(ctx, s, ws)
	if err != nil {
		t.Fatal(err)
	}
	defer conns.Close()
	rt, err := runtime.New(s, conns)
	if err != nil {
		t.Fatal(err)
	}
	rt.Sources = conns
	rt.Mailer = &email.Log{W: io.Discard} // approving emails the customer

	c := &client{}
	user := interp.NewRecord().Set("email", interp.Text("ops@example.com")).Set("role", interp.Text("manager"))
	sess, err := rt.NewSession(ctx, c, user)
	if err != nil {
		t.Fatal(err)
	}
	// The dashboard's query ran against Postgres.
	v, err := sess.View(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range v.Parts {
		if p.ID == "pending" {
			if b, _ := json.Marshal(p.Value); !strings.Contains(string(b), `"id":4`) || strings.Contains(string(b), `"id":3`) {
				t.Errorf("pending = %s", b)
			}
		}
	}

	if err := sess.GoToCard(ctx, "refund-request"); err != nil {
		t.Fatal(err)
	}
	if err := sess.Event(ctx, "approve", "click"); err != nil {
		t.Fatal(err)
	}
	if strings.Join(c.notes, "|") != "Refund approved" {
		t.Fatalf("notes = %v", c.notes)
	}
	if len(paid) != 1 || paid[0]["orderId"] != 5001.0 || paid[0]["amount"] != 120.0 {
		t.Errorf("payments got %v", paid)
	}
	bg := s.Background("refund-request")
	stored, err := conns.Get(ctx, bg, interp.Number(1))
	if err != nil {
		t.Fatal(err)
	}
	if stored.Get("status") != interp.Text("approved") || stored.Get("paymentRef") != interp.Text("pay_777") || stored.Get("approvedBy") != interp.Text("ops@example.com") {
		t.Errorf("stored = %s", interp.FormatText(stored))
	}

	// sql runs against the stack's only postgres source.
	rows, err := sess.SQL(ctx, `SELECT count(*) AS n FROM refund_requests WHERE status = $1`, []interp.Value{interp.Text("approved")}, "")
	if err != nil || interp.FormatText(rows) != `[{"n":2}]` {
		t.Errorf("sql = %v, %v", rows, err)
	}
}
