package cli

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// syncBuffer is a bytes.Buffer safe to read while serve writes to it.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func TestServe(t *testing.T) {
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
		done <- Main(ctx, []string{"serve", "--data", "memory", "../../examples/refunds"}, strings.NewReader(""), &out, &errOut)
	}()

	var addr net.Addr
	select {
	case addr = <-addrs:
	case <-time.After(5 * time.Second):
		t.Fatalf("serve did not listen; stderr %q", errOut.String())
	}
	resp, err := http.Get("http://" + addr.String() + "/")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(body), "<!doctype html>") {
		t.Errorf("GET / = %d %q", resp.StatusCode, body)
	}

	cancel()
	if code := <-done; code != exitOK {
		t.Errorf("exit %d, stderr %q", code, errOut.String())
	}
	if !strings.Contains(out.String(), "Serving Refunds at http://"+addr.String()) {
		t.Errorf("stdout %q", out.String())
	}
}

func TestServeErrors(t *testing.T) {
	bad := t.TempDir()
	os.MkdirAll(filepath.Join(bad, "cards", "c"), 0o755)
	os.WriteFile(filepath.Join(bad, "stack.yaml"), []byte("name: S\n"), 0o644)
	os.WriteFile(filepath.Join(bad, "cards", "c", "card.yaml"), []byte("name: C\n"), 0o644)
	os.WriteFile(filepath.Join(bad, "cards", "c", "card.pat"), []byte("on openCard\n  notify x\nend openCard\n"), 0o644)

	emptyWS := filepath.Join(t.TempDir(), "elmsley.yaml")
	os.WriteFile(emptyWS, []byte("sources: {}\n"), 0o644)

	invalid := t.TempDir()
	os.WriteFile(filepath.Join(invalid, "stack.yaml"), []byte("nom: S\n"), 0o644)

	ctx := context.Background()
	tests := []struct {
		name string
		args []string
		code int
		want string // in stdout+stderr
	}{
		{"no stack", []string{"serve"}, exitUsage, "Usage: elmsley serve"},
		{"bad flag", []string{"serve", "--nope", bad}, exitUsage, "flag provided but not defined"},
		{"script errors", []string{"serve", bad}, exitError, "x is not set"},
		{"invalid stack", []string{"serve", invalid}, exitError, "field nom not found"},
		{"missing dir", []string{"serve", filepath.Join(bad, "nope")}, exitError, "no such file"},
		{"bad data mode", []string{"serve", "--data", "cloud", "../../examples/refunds"}, exitUsage, "--data must be seed, memory, live or auto"},
		{"live without workspace", []string{"serve", "--data", "live", "--workspace", filepath.Join(bad, "none.yaml"), "../../examples/refunds"}, exitError, "no such file"},
		{"live with missing source", []string{"serve", "--data", "live", "--workspace", emptyWS, "../../examples/refunds"}, exitError, `source "billing-db": not defined in the workspace`},
		{"unknown environment", []string{"serve", "--env", "staging", "--workspace", emptyWS, "../../examples/refunds"}, exitError, `no environment "staging" (it defines none)`},
		{"environment without workspace", []string{"serve", "--env", "staging", "--workspace", filepath.Join(bad, "none.yaml"), "../../examples/refunds"}, exitError, "no such file"},
		{"check with unknown environment", []string{"check", "--live", "--env", "qa", "--workspace", emptyWS, "../../examples/refunds"}, exitError, `no environment "qa"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, out, errOut := runCLI(t, ctx, "", tt.args...)
			if code != tt.code || !strings.Contains(out+errOut, tt.want) {
				t.Errorf("exit %d, out %q, err %q", code, out, errOut)
			}
		})
	}

	listen = func(string, string) (net.Listener, error) { return nil, io.ErrClosedPipe }
	defer func() { listen = net.Listen }()
	if code, _, errOut := runCLI(t, ctx, "", "serve", "--data", "memory", "../../examples/refunds"); code != exitError || !strings.Contains(errOut, "closed pipe") {
		t.Errorf("listen failure: exit %d, stderr %q", code, errOut)
	}
}
