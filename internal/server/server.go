// Package server serves a running stack to browsers.
//
// The page and its assets are static; everything else happens over one
// WebSocket per browser tab, which gets its own runtime.Session. Messages are
// JSON objects with a "type".
//
// Browser to server:
//
//	{"type":"click",  "part":"approve"}
//	{"type":"change", "part":"amount", "value":"150"}
//	{"type":"go",     "dir":"next"}          next | previous | first | last
//	{"type":"go",     "card":"dashboard"}    a card, or a bound background's ID
//	{"type":"save"} {"type":"revert"} {"type":"new"} {"type":"delete"}
//	{"type":"answer", "id":3, "ok":true, "value":"text"}   reply to a dialog
//
// Server to browser:
//
//	{"type":"view",   "view":{…}}           after every event; see runtime.View
//	{"type":"notify", "message":"…"}
//	{"type":"dialog", "id":3, "kind":"ask"|"confirm", "prompt":"…"}
//	{"type":"error",  "message":"…"}
//
// Scripts run on the server. While a script waits for a dialog answer the
// session processes nothing else; answers are read by a separate goroutine.
package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"sync"

	"github.com/coder/websocket"

	"github.com/richardwooding/elmsley/internal/patter/ast"
	"github.com/richardwooding/elmsley/internal/patter/interp"
	"github.com/richardwooding/elmsley/internal/runtime"
)

// Options configures a Server.
type Options struct {
	// Assets holds index.html and the files it loads.
	Assets fs.FS
	// User returns what `the user` is for a new connection.
	User func(r *http.Request) *interp.Record
}

// Server serves one stack.
type Server struct {
	rt   *runtime.Runtime
	opts Options
	mux  *http.ServeMux
}

// New returns a server for rt.
func New(rt *runtime.Runtime, opts Options) *Server {
	s := &Server{rt: rt, opts: opts, mux: http.NewServeMux()}
	s.mux.HandleFunc("GET /ws", s.serveWS)
	s.mux.Handle("GET /", http.FileServerFS(opts.Assets))
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.mux.ServeHTTP(w, r) }

// inMsg is any message from the browser.
type inMsg struct {
	Type  string `json:"type"`
	Part  string `json:"part,omitempty"`
	Value any    `json:"value,omitempty"`
	Dir   string `json:"dir,omitempty"`
	Card  string `json:"card,omitempty"`
	ID    int    `json:"id,omitempty"`
	OK    bool   `json:"ok,omitempty"`
}

// outMsg is any message to the browser.
type outMsg struct {
	Type    string        `json:"type"`
	View    *runtime.View `json:"view,omitempty"`
	Message string        `json:"message,omitempty"`
	ID      int           `json:"id,omitempty"`
	Kind    string        `json:"kind,omitempty"`
	Prompt  string        `json:"prompt,omitempty"`
}

func (s *Server) serveWS(w http.ResponseWriter, r *http.Request) {
	ws, err := websocket.Accept(w, r, nil) // rejects cross-origin requests
	if err != nil {
		return
	}
	defer ws.CloseNow()

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	c := &conn{ws: ws, events: make(chan inMsg, 64), answers: map[int]chan inMsg{}}
	go func() {
		c.read(ctx)
		cancel()
	}()

	var user *interp.Record
	if s.opts.User != nil {
		user = s.opts.User(r)
	}
	sess, err := s.rt.NewSession(ctx, c, user)
	if sess == nil {
		c.send(ctx, outMsg{Type: "error", Message: err.Error()})
		ws.Close(websocket.StatusInternalError, "could not start")
		return
	}
	if err != nil {
		c.send(ctx, outMsg{Type: "error", Message: err.Error()})
	}
	c.sendView(ctx, sess)

	for {
		select {
		case <-ctx.Done():
			return
		case m := <-c.events:
			if err := handle(ctx, sess, m); err != nil {
				if ctx.Err() != nil {
					return
				}
				c.send(ctx, outMsg{Type: "error", Message: err.Error()})
			}
			c.sendView(ctx, sess)
		}
	}
}

// handle applies one browser message to the session.
func handle(ctx context.Context, sess *runtime.Session, m inMsg) error {
	switch m.Type {
	case "click":
		return sess.Event(ctx, m.Part, "click")
	case "change":
		return sess.Change(ctx, m.Part, m.Value)
	case "go":
		if m.Card != "" {
			return sess.GoToCard(ctx, m.Card)
		}
		dir, ok := map[string]ast.GoDir{"next": ast.GoNext, "previous": ast.GoPrevious, "first": ast.GoFirst, "last": ast.GoLast}[m.Dir]
		if !ok {
			return fmt.Errorf("unknown direction %q", m.Dir)
		}
		return sess.Navigate(ctx, dir)
	case "save":
		return sess.SaveRecord(ctx)
	case "revert":
		return sess.RevertRecord(ctx)
	case "new":
		return sess.NewRecordHere(ctx)
	case "delete":
		return sess.DeleteRecordHere(ctx)
	}
	return fmt.Errorf("unknown message type %q", m.Type)
}

// conn is one browser connection. It implements runtime.Client.
type conn struct {
	ws      *websocket.Conn
	writeMu sync.Mutex
	events  chan inMsg

	mu      sync.Mutex
	nextID  int
	answers map[int]chan inMsg // dialogs waiting for an answer
}

// read receives messages until the connection closes, routing dialog
// answers to their waiting dialog and everything else to events.
func (c *conn) read(ctx context.Context) {
	for {
		_, data, err := c.ws.Read(ctx)
		if err != nil {
			return
		}
		var m inMsg
		if err := json.Unmarshal(data, &m); err != nil {
			c.send(ctx, outMsg{Type: "error", Message: "malformed message"})
			continue
		}
		if m.Type == "answer" {
			c.mu.Lock()
			ch := c.answers[m.ID]
			delete(c.answers, m.ID)
			c.mu.Unlock()
			if ch != nil {
				ch <- m
			}
			continue
		}
		select {
		case c.events <- m:
		default:
			c.send(ctx, outMsg{Type: "error", Message: "too many events at once; slow down"})
		}
	}
}

func (c *conn) send(ctx context.Context, m outMsg) error {
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	return c.ws.Write(ctx, websocket.MessageText, data)
}

func (c *conn) sendView(ctx context.Context, sess *runtime.Session) {
	v, err := sess.View(ctx)
	if err != nil {
		c.send(ctx, outMsg{Type: "error", Message: err.Error()})
		return
	}
	c.send(ctx, outMsg{Type: "view", View: v})
}

func (c *conn) Notify(ctx context.Context, msg string) error {
	return c.send(ctx, outMsg{Type: "notify", Message: msg})
}

func (c *conn) Ask(ctx context.Context, prompt string) (string, bool, error) {
	m, err := c.dialog(ctx, "ask", prompt)
	if err != nil || !m.OK {
		return "", false, err
	}
	s, _ := m.Value.(string)
	return s, true, nil
}

func (c *conn) Confirm(ctx context.Context, prompt string) (bool, error) {
	m, err := c.dialog(ctx, "confirm", prompt)
	return err == nil && m.OK, err
}

// dialog shows a dialog and waits for its answer.
func (c *conn) dialog(ctx context.Context, kind, prompt string) (inMsg, error) {
	c.mu.Lock()
	c.nextID++
	id := c.nextID
	ch := make(chan inMsg, 1)
	c.answers[id] = ch
	c.mu.Unlock()

	if err := c.send(ctx, outMsg{Type: "dialog", ID: id, Kind: kind, Prompt: prompt}); err != nil {
		return inMsg{}, err
	}
	select {
	case m := <-ch:
		return m, nil
	case <-ctx.Done():
		return inMsg{}, ctx.Err()
	}
}
