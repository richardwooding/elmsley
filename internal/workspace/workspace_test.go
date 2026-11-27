package workspace

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func write(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "elmsley.yaml")
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func env(vars map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) { v, ok := vars[k]; return v, ok }
}

func TestLoad(t *testing.T) {
	p := write(t, `sources:
  billing-db:
    url: postgres://app:${DB_PASSWORD}@db.internal/billing
  payments:
    url: https://payments.example.com/api
    headers:
      Authorization: Bearer ${PAYMENTS_TOKEN}
      X-Static: plain
    timeout: 5s
`)
	ws, err := Load(p, env(map[string]string{"DB_PASSWORD": "s3cret", "PAYMENTS_TOKEN": "tok"}))
	if err != nil {
		t.Fatal(err)
	}
	db, _ := ws.Source("billing-db")
	if db.URL != "postgres://app:s3cret@db.internal/billing" {
		t.Errorf("url = %s", db.URL)
	}
	pay, _ := ws.Source("payments")
	if pay.Headers["Authorization"] != "Bearer tok" || pay.Headers["X-Static"] != "plain" || pay.Timeout != 5*time.Second {
		t.Errorf("payments = %+v", pay)
	}
	if _, err := ws.Source("nope"); !errors.Is(err, ErrNoSource) || !strings.Contains(err.Error(), p) {
		t.Errorf("missing source: %v", err)
	}
}

func TestLoadErrors(t *testing.T) {
	tests := []struct{ content, want string }{
		{"sources:\n  db:\n    url: postgres://${MISSING}@x/y\n", `source "db": url uses ${MISSING}, which is not set`},
		{"sources:\n  api:\n    url: https://x\n    headers:\n      Authorization: Bearer ${NOPE}\n", `source "api": header Authorization uses ${NOPE}, which is not set`},
		{"sources:\n  db: {}\n", `source "db": url is required`},
		{"sources:\n  db:\n    url: x\n    password: y\n", "field password not found"},
		{"sources: [\n", "did not find expected node content"},
	}
	for _, tt := range tests {
		_, err := Load(write(t, tt.content), env(nil))
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%q: got %v, want %q", tt.content, err, tt.want)
		}
	}
	if _, err := Load(filepath.Join(t.TempDir(), "missing.yaml"), nil); err == nil {
		t.Error("missing file should fail")
	}
	// The real environment is the default.
	t.Setenv("ELMSLEY_WS_TEST", "from-env")
	ws, err := Load(write(t, "sources:\n  api:\n    url: https://${ELMSLEY_WS_TEST}.example\n"), nil)
	if err != nil || ws.Sources["api"].URL != "https://from-env.example" {
		t.Errorf("os env: %v %v", ws, err)
	}
}
