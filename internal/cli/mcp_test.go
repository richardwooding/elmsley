package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestMCP(t *testing.T) {
	requests := []string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"get_refund_request","arguments":{"key":1}}}`,
	}
	// Like a real client, keep stdin open until the last reply arrives.
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	var stderr syncBuffer
	done := make(chan int, 1)
	go func() {
		done <- Main(context.Background(), []string{"mcp", "--data", "memory", "../../examples/refunds"}, inR, outW, &stderr)
		outW.Close()
	}()
	go func() {
		for _, r := range requests {
			io.WriteString(inW, r+"\n")
		}
	}()
	var stdout strings.Builder
	sc := bufio.NewScanner(outR)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	// Replies may come in any order; read until all three have.
	seen := map[float64]bool{}
	for len(seen) < 3 && sc.Scan() {
		stdout.WriteString(sc.Text() + "\n")
		var m map[string]any
		if json.Unmarshal(sc.Bytes(), &m) == nil {
			if id, ok := m["id"].(float64); ok {
				seen[id] = true
			}
		}
	}
	inW.Close()
	go io.Copy(io.Discard, outR)
	if code := <-done; code != exitOK {
		t.Fatalf("exit %d\nstderr:\n%s", code, stderr.String())
	}
	// stdout carries only protocol messages.
	replies := map[float64]map[string]any{}
	for _, line := range strings.Split(strings.TrimSpace(stdout.String()), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("stdout line is not JSON: %q", line)
		}
		if id, ok := m["id"].(float64); ok {
			replies[id] = m
		}
	}
	if len(replies) != 3 {
		t.Fatalf("replies = %v", replies)
	}
	tools := replies[2]["result"].(map[string]any)["tools"].([]any)
	if len(tools) != 10 {
		t.Errorf("tools = %v", tools)
	}
	got, _ := json.Marshal(replies[3]["result"].(map[string]any)["structuredContent"])
	if !strings.Contains(string(got), `"customerEmail":"ada@example.com"`) {
		t.Errorf("get_refund_request = %s", got)
	}
	log := stderr.String()
	if !strings.Contains(log, "elmsley mcp: serving Refunds over stdio (seed data in memory; email logged, not sent; agent acts as ") ||
		!strings.Contains(log, `mcp: get_refund_request {"key":1} → ok`) {
		t.Errorf("stderr:\n%s", log)
	}
}

func TestMCPErrors(t *testing.T) {
	tests := []struct {
		args []string
		code int
		want string
	}{
		{[]string{"mcp"}, exitUsage, "Usage: elmsley mcp [flags] stack-dir"},
		{[]string{"mcp", "--data", "cloud", "../../examples/refunds"}, exitUsage, "elmsley mcp: --data must be seed, memory, live or auto"},
		{[]string{"mcp", "../../examples/nope"}, exitError, "elmsley mcp:"},
	}
	for _, tt := range tests {
		var stdout, stderr bytes.Buffer
		code := Main(context.Background(), tt.args, strings.NewReader(""), &stdout, &stderr)
		if code != tt.code || !strings.Contains(stderr.String()+stdout.String(), tt.want) {
			t.Errorf("%v: exit %d, output:\n%s%s", tt.args, code, stdout.String(), stderr.String())
		}
		if tt.code != exitUsage && stdout.Len() > 0 {
			t.Errorf("%v: wrote to stdout: %s", tt.args, stdout.String())
		}
	}
}

// serve offers /mcp to the agents in the workspace's mcp section.
func TestServeMCP(t *testing.T) {
	secret := strings.Repeat("e5", 16)
	t.Setenv("CI_AGENT_TOKEN", secret)
	ws := filepath.Join(t.TempDir(), "elmsley.yaml")
	yaml := "sources: {}\nmcp:\n  tokens:\n    - name: ci-agent\n      token: ${CI_AGENT_TOKEN}\n      role: manager\n"
	if err := os.WriteFile(ws, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	addrs := make(chan net.Addr, 1)
	listen = func(network, addr string) (net.Listener, error) {
		ln, err := net.Listen(network, "127.0.0.1:0")
		if err == nil {
			addrs <- ln.Addr()
		}
		return ln, err
	}
	defer func() { listen = net.Listen }()

	ctx, cancel := context.WithCancel(context.Background())
	var out, errOut syncBuffer
	done := make(chan int)
	go func() {
		done <- Main(ctx, []string{"serve", "--data", "memory", "--edit=false", "--ai=false", "--workspace", ws, "../../examples/refunds"},
			strings.NewReader(""), &out, &errOut)
	}()
	var addr net.Addr
	select {
	case addr = <-addrs:
	case <-time.After(5 * time.Second):
		t.Fatalf("serve did not listen; stderr %q", errOut.String())
	}
	url := "http://" + addr.String() + "/mcp"

	if res, err := http.Post(url, "application/json", strings.NewReader("{}")); err != nil || res.StatusCode != http.StatusUnauthorized {
		t.Errorf("without a token: %v %v", res.StatusCode, err)
	}
	tr := &sdk.StreamableClientTransport{Endpoint: url, HTTPClient: &http.Client{Transport: bearerTransport(secret)}, DisableStandaloneSSE: true}
	cs, err := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, tr, nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := cs.CallTool(ctx, &sdk.CallToolParams{Name: "get_refund_request", Arguments: map[string]any{"key": 2}})
	if err != nil || res.IsError {
		t.Fatalf("get: %v %+v", err, res)
	}
	got, _ := json.Marshal(res.StructuredContent)
	if !strings.Contains(string(got), `"customerEmail":"grace@example.com"`) {
		t.Errorf("get_refund_request = %s", got)
	}
	cs.Close()

	cancel()
	if code := <-done; code != exitOK {
		t.Errorf("exit %d, stderr %q", code, errOut.String())
	}
	if !strings.Contains(out.String(), "; MCP at /mcp for ci-agent)") {
		t.Errorf("stdout %q", out.String())
	}
	if !strings.Contains(errOut.String(), `mcp: ci-agent: get_refund_request {"key":2} → ok`) {
		t.Errorf("stderr %q", errOut.String())
	}
}

type bearerTransport string

func (b bearerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+string(b))
	return http.DefaultTransport.RoundTrip(r)
}

// runMCP runs `elmsley mcp` with args, sends requests, and returns the
// replies by id once n replies have arrived, and stderr.
func runMCP(t *testing.T, args []string, requests []string, n int) (map[float64]map[string]any, string) {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	var stderr syncBuffer
	done := make(chan int, 1)
	go func() {
		done <- Main(context.Background(), append([]string{"mcp"}, args...), inR, outW, &stderr)
		outW.Close()
	}()
	go func() {
		for _, r := range requests {
			io.WriteString(inW, r+"\n")
		}
	}()
	replies := map[float64]map[string]any{}
	sc := bufio.NewScanner(outR)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for len(replies) < n && sc.Scan() {
		var m map[string]any
		if json.Unmarshal(sc.Bytes(), &m) == nil {
			if id, ok := m["id"].(float64); ok {
				replies[id] = m
			}
		}
	}
	inW.Close()
	go io.Copy(io.Discard, outR)
	if code := <-done; code != exitOK {
		t.Fatalf("exit %d\nstderr:\n%s", code, stderr.String())
	}
	return replies, stderr.String()
}

// Over stdio, email.send is logged to stderr as serve does, not refused (#24).
func TestMCPEmail(t *testing.T) {
	replies, stderr := runMCP(t, []string{"--data", "memory", "../../examples/loan-desk"}, []string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"loan_send_reminder","arguments":{"key":1,"confirm":true}}}`,
	}, 2)
	got, _ := json.Marshal(replies[2]["result"])
	if strings.Contains(string(got), "not set up") || strings.Contains(string(got), `"isError":true`) {
		t.Errorf("send_reminder = %s", got)
	}
	if !strings.Contains(stderr, "elmsley mcp: serving Loan Desk over stdio (seed data in memory; email logged, not sent;") ||
		!strings.Contains(stderr, "email (not sent) to") {
		t.Errorf("stderr:\n%s", stderr)
	}
}
