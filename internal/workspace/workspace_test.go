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
	ws, err := Load(p, "", env(map[string]string{"DB_PASSWORD": "s3cret", "PAYMENTS_TOKEN": "tok"}))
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
		{"sources:\n  db: {}\n", `source "db": url (or, for a sqlite source, path) is required`},
		{"sources:\n  db:\n    url: x\n    password: y\n", "field password not found"},
		{"sources: [\n", "did not find expected node content"},
	}
	for _, tt := range tests {
		_, err := Load(write(t, tt.content), "", env(nil))
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%q: got %v, want %q", tt.content, err, tt.want)
		}
	}
	if _, err := Load(filepath.Join(t.TempDir(), "missing.yaml"), "", nil); err == nil {
		t.Error("missing file should fail")
	}
	// The real environment is the default.
	t.Setenv("ELMSLEY_WS_TEST", "from-env")
	ws, err := Load(write(t, "sources:\n  api:\n    url: https://${ELMSLEY_WS_TEST}.example\n"), "", nil)
	if err != nil || ws.Sources["api"].URL != "https://from-env.example" {
		t.Errorf("os env: %v %v", ws, err)
	}
}

func TestEnvironments(t *testing.T) {
	p := write(t, `sources:
  db:
    url: postgres://localhost/dev
  api:
    url: https://api.dev.example
ai:
  model: claude-opus-5-5
environments:
  staging:
    sources:
      db:
        url: postgres://app:${STAGING_PW}@staging/billing
    ai:
      model: claude-sonnet-5-5
  prod:
    sources:
      db:
        url: ${PROD_DB_URL}
  empty:
`)
	// Without an environment, prod's unset secret does not matter.
	ws, err := Load(p, "", env(nil))
	if err != nil || ws.Env != "" || ws.Sources["db"].URL != "postgres://localhost/dev" {
		t.Fatalf("top level: %+v, %v", ws, err)
	}

	// An environment replaces sources by name and keeps the rest.
	ws, err = Load(p, "staging", env(map[string]string{"STAGING_PW": "pw"}))
	if err != nil {
		t.Fatal(err)
	}
	if ws.Env != "staging" || ws.Sources["db"].URL != "postgres://app:pw@staging/billing" || ws.Sources["api"].URL != "https://api.dev.example" || ws.AI.Model != "claude-sonnet-5-5" {
		t.Errorf("staging: %+v %+v", ws.Sources, ws.AI)
	}
	if ws, err := Load(p, "empty", env(nil)); err != nil || ws.Sources["db"].URL != "postgres://localhost/dev" {
		t.Errorf("empty environment: %+v, %v", ws, err)
	}

	// Only the chosen environment's secrets must be set.
	if _, err := Load(p, "prod", env(nil)); err == nil || !strings.Contains(err.Error(), `source "db": url uses ${PROD_DB_URL}, which is not set`) {
		t.Errorf("prod without its secret: %v", err)
	}
	if _, err := Load(p, "qa", env(nil)); err == nil || !strings.HasSuffix(err.Error(), `no environment "qa" (it defines empty, prod, staging)`) {
		t.Errorf("unknown environment: %v", err)
	}
	if _, err := Load(write(t, "sources: {}\n"), "qa", env(nil)); err == nil || !strings.HasSuffix(err.Error(), `no environment "qa" (it defines none)`) {
		t.Errorf("no environments: %v", err)
	}
}

func TestEmail(t *testing.T) {
	p := write(t, `sources: {}
email:
  from: Refunds <refunds@example.com>
  smtp:
    host: smtp.example.com
    username: ${SMTP_USER}
    password: ${SMTP_PASSWORD}
environments:
  dev:
    email:
      from: dev@localhost.test
      smtp:
        host: localhost
        port: 1025
        tls: none
`)
	ws, err := Load(p, "", env(map[string]string{"SMTP_USER": "u", "SMTP_PASSWORD": "pw"}))
	if err != nil {
		t.Fatal(err)
	}
	if e := ws.Email; e.From != "Refunds <refunds@example.com>" || *e.SMTP != (SMTP{Host: "smtp.example.com", Username: "u", Password: "pw"}) {
		t.Errorf("email = %+v %+v", e, e.SMTP)
	}
	// An environment replaces the section, and needs none of its secrets.
	dev, err := Load(p, "dev", env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if e := dev.Email; e.From != "dev@localhost.test" || *e.SMTP != (SMTP{Host: "localhost", Port: 1025, TLS: "none"}) {
		t.Errorf("dev email = %+v %+v", e, e.SMTP)
	}
	none, err := Load(write(t, "sources: {}\n"), "", env(nil))
	if err != nil || none.Email != nil {
		t.Errorf("no section: %+v, %v", none.Email, err)
	}
}

func TestEmailProblems(t *testing.T) {
	tests := []struct{ yaml, want string }{
		{"email:\n  smtp:\n    host: h\n", "email: from is required"},
		{"email:\n  from: nobody\n  smtp:\n    host: h\n", `email: from "nobody" is not an email address`},
		{"email:\n  from: a@example.com\n", "email: smtp.host is required"},
		{"email:\n  from: a@example.com\n  smtp:\n    host: h\n    tls: ssl\n", `email: smtp.tls must be starttls, implicit or none, not "ssl"`},
		{"email:\n  from: a@example.com\n  smtp:\n    host: smtp.example.com\n    tls: none\n    username: u\n    password: p\n",
			"email: tls: none would send the password unencrypted; use it only for a relay on this machine"},
		{"email:\n  from: a@example.com\n  smtp:\n    host: h\n    username: u\n", "email: smtp.password is required with a username"},
		{"email:\n  from: a@example.com\n  smtp:\n    host: h\n    port: 70000\n", "email: smtp.port 70000 is not a port number"},
		{"email:\n  from: a@example.com\n  smtp:\n    host: h\n    password: ${MISSING}\n", "email: smtp.password uses ${MISSING}, which is not set"},
		{"email:\n  from: a@example.com\n  smtp:\n    host: h\n    secure: true\n", "field secure not found"},
	}
	for _, tt := range tests {
		p := write(t, tt.yaml)
		_, err := Load(p, "", env(nil))
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%q: got %v, want %s", tt.yaml, err, tt.want)
		}
	}
}

func TestMCPTokens(t *testing.T) {
	secret := strings.Repeat("a1", 16)
	p := write(t, `sources: {}
mcp:
  tokens:
    - name: ops-agent
      token: ${OPS_TOKEN}
      email: ops@example.com
    - name: reviewer
      token: ${REVIEW_TOKEN}
      role: manager
`)
	ws, err := Load(p, "", env(map[string]string{"OPS_TOKEN": secret, "REVIEW_TOKEN": strings.Repeat("b2", 16)}))
	if err != nil {
		t.Fatal(err)
	}
	if got := *ws.MCP.Tokens[0]; got != (Token{Name: "ops-agent", Token: secret, Role: "user", Email: "ops@example.com"}) {
		t.Errorf("token 1 = %+v", got)
	}
	if ws.MCP.Tokens[1].Role != "manager" {
		t.Errorf("token 2 = %+v", *ws.MCP.Tokens[1])
	}
}

func TestMCPTokenProblems(t *testing.T) {
	long := strings.Repeat("x", 32)
	vars := env(map[string]string{"LONG": long, "SHORT": "abc", "LONG2": long})
	tests := []struct{ yaml, want string }{
		{"mcp:\n  tokens:\n    - token: ${LONG}\n", "mcp: token 1: name is required"},
		{"mcp:\n  tokens:\n    - name: Ops Agent\n      token: ${LONG}\n", `mcp: token "Ops Agent": names must be lower-case kebab-case`},
		{"mcp:\n  tokens:\n    - name: a\n", `mcp: token "a": token is required`},
		{"mcp:\n  tokens:\n    - name: a\n      token: " + long + "\n", `mcp: token "a": write the token as ${NAME}, read from the environment, not in the file`},
		{"mcp:\n  tokens:\n    - name: a\n      token: ${SHORT}\n", `mcp: token "a": the token must be at least 32 characters; make one with: openssl rand -hex 32`},
		{"mcp:\n  tokens:\n    - name: a\n      token: ${MISSING}\n", `mcp: token "a": token uses ${MISSING}, which is not set`},
		{"mcp:\n  tokens:\n    - name: a\n      token: ${LONG}\n    - name: a\n      token: ${SHORT}x${LONG}\n", `mcp: token "a" is listed twice`},
		{"mcp:\n  tokens:\n    - name: a\n      token: ${LONG}\n    - name: b\n      token: ${LONG2}\n", `mcp: token "b": two agents have the same token`},
		{"mcp:\n  tokens:\n    - name: a\n      token: ${LONG}\n      scope: all\n", "field scope not found"},
	}
	for _, tt := range tests {
		_, err := Load(write(t, tt.yaml), "", vars)
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%q: got %v, want %s", tt.yaml, err, tt.want)
		}
	}
}

// The AI panel's web access and MCP servers.
func TestAIServers(t *testing.T) {
	ws, err := Load(write(t, `sources: {}
ai:
  web: false
  mcp_servers:
    - name: github
      url: https://example.com/mcp
      token: ${GH}
    - name: files
      command: [npx, -y, server, "${DIR}"]
      env: { LOG: "${LOG}" }
`), "", env(map[string]string{"GH": "tok", "DIR": "/srv/recipes", "LOG": "warn"}))
	if err != nil {
		t.Fatal(err)
	}
	if ws.AI.WebAllowed() {
		t.Error("web: false")
	}
	gh, files := ws.AI.MCPServers[0], ws.AI.MCPServers[1]
	if gh.URL != "https://example.com/mcp" || gh.Token != "tok" || len(gh.Command) != 0 {
		t.Errorf("github = %+v", gh)
	}
	if strings.Join(files.Command, " ") != "npx -y server /srv/recipes" || files.Env["LOG"] != "warn" {
		t.Errorf("files = %+v", files)
	}
	var none *AI
	if !none.WebAllowed() || !(&AI{}).WebAllowed() {
		t.Error("the web is allowed by default")
	}
}

func TestAIServerProblems(t *testing.T) {
	for _, tt := range []struct{ servers, want string }{
		{"    - url: https://x\n", "mcp server 1 needs a name"},
		{"    - name: Bad_Name\n      url: https://x\n", "names must be lower-case kebab-case"},
		{"    - name: a\n      url: https://x\n    - name: a\n      url: https://y\n", `"a": named twice`},
		{"    - name: a\n", "give url (a remote server) or command (a local one)"},
		{"    - name: a\n      url: https://x\n      command: [x]\n", "give url (a remote server) or command (a local one)"},
		{"    - name: a\n      url: http://x\n", "url must start with https://"},
		{"    - name: a\n      command: [x]\n      token: t\n", "token is only for a remote (url) server"},
		{"    - name: a\n      url: https://x\n      token: ${NOPE}\n", "ai: mcp server a token uses ${NOPE}, which is not set"},
	} {
		_, err := Load(write(t, "sources: {}\nai:\n  mcp_servers:\n"+tt.servers), "", env(nil))
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%q: got %v, want %q", tt.servers, err, tt.want)
		}
	}
}
