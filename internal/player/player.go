// Package player runs an exported stack on this computer: it finds the
// stack joined to the running executable, unpacks it into the user's app
// data, and serves it on 127.0.0.1 with its records kept in a local file.
// cmd/elmsley-player shows the result in a native window.
package player

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"time"

	"github.com/richardwooding/elmsley/internal/bundle"
	"github.com/richardwooding/elmsley/internal/email"
	"github.com/richardwooding/elmsley/internal/patter/check"
	"github.com/richardwooding/elmsley/internal/patter/interp"
	"github.com/richardwooding/elmsley/internal/runtime"
	"github.com/richardwooding/elmsley/internal/server"
	"github.com/richardwooding/elmsley/internal/stack"
	"github.com/richardwooding/elmsley/internal/stackcheck"
	"github.com/richardwooding/elmsley/web"
)

// ErrNoStack means the executable is a bare player, with no stack joined to it.
var ErrNoStack = errors.New("this player has no stack; export one from Elmsley's editor")

// App is a stack being served for a window.
type App struct {
	Name    string // the stack's name, for the window title
	URL     string // where the window should point
	DataDir string // where its files and records live

	srv  *server.Server
	http *http.Server
	logs io.Closer
}

// Start unpacks the stack joined to the executable at exePath into
// dataRoot (normally os.UserConfigDir()/Elmsley Apps) and serves it.
func Start(exePath, dataRoot string) (*App, error) {
	stackZip, err := bundle.Find(exePath)
	if err != nil {
		return nil, err
	}
	if stackZip == nil {
		return nil, ErrNoStack
	}
	return start(stackZip, dataRoot)
}

func start(stackZip []byte, dataRoot string) (*App, error) {
	// Unpack once per version of the stack; the records outlive versions.
	staging := filepath.Join(dataRoot, ".unpack-"+bundle.Hash(stackZip))
	if err := os.RemoveAll(staging); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(staging, 0o755); err != nil {
		return nil, err
	}
	if err := bundle.Extract(stackZip, staging); err != nil {
		return nil, err
	}
	probe, err := stack.Load(staging)
	if err != nil {
		return nil, err
	}
	home := filepath.Join(dataRoot, bundle.Slug(probe.Name))
	dir := filepath.Join(home, "stack-"+bundle.Hash(stackZip))
	if _, err := os.Stat(dir); err != nil {
		if err := os.MkdirAll(home, 0o755); err != nil {
			return nil, err
		}
		if err := os.Rename(staging, dir); err != nil {
			return nil, err
		}
		removeOld(home, filepath.Base(dir))
	} else {
		os.RemoveAll(staging)
	}

	s, err := stack.Load(dir)
	if err != nil {
		return nil, err
	}
	var problems []string
	for _, d := range stackcheck.Stack(s) {
		if d.Severity == check.Error {
			problems = append(problems, d.String())
		}
	}
	if len(problems) > 0 {
		return nil, fmt.Errorf("the stack has errors:\n%s", strings.Join(problems, "\n"))
	}
	store, err := runtime.OpenFileStore(s, filepath.Join(home, "records.json"))
	if err != nil {
		return nil, err
	}
	rt, err := runtime.New(s, store)
	if err != nil {
		return nil, err
	}
	logs, err := os.OpenFile(filepath.Join(home, "email.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return nil, err
	}
	rt.Mailer = &email.Log{W: logs}
	name := "user"
	if u, err := user.Current(); err == nil && u.Username != "" {
		name = u.Username
	}
	srv := server.New(rt, server.Options{
		Assets: web.Assets(),
		User: func(*http.Request) *interp.Record {
			return interp.NewRecord().Set("name", interp.Text(name)).Set("role", interp.Text("admin"))
		},
	})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		logs.Close()
		return nil, err
	}
	hs := &http.Server{Handler: srv, ReadHeaderTimeout: 10 * time.Second}
	go hs.Serve(ln)
	return &App{Name: s.Name, URL: "http://" + ln.Addr().String() + "/", DataDir: home, srv: srv, http: hs, logs: logs}, nil
}

// removeOld removes unpacked copies of earlier versions of the stack.
func removeOld(home, keep string) {
	entries, _ := os.ReadDir(home)
	for _, e := range entries {
		if e.IsDir() && strings.HasPrefix(e.Name(), "stack-") && e.Name() != keep {
			os.RemoveAll(filepath.Join(home, e.Name()))
		}
	}
}

// Close stops serving.
func (a *App) Close() {
	a.srv.CloseSessions()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	a.http.Shutdown(ctx)
	a.logs.Close()
}
