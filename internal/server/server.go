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
// Editing (when the server has an editor; see edit.Op for operations):
//
//	{"type":"editStart"} {"type":"editStop"}
//	{"type":"edit",   "op":{"op":"updatePart", "card":"dashboard", "part":"refresh", "set":{"row":3}}}
//	{"type":"script", "op":{"card":"dashboard", "part":"refresh"}}   fetch a script to edit
//
// Server to browser:
//
//	{"type":"view",   "view":{…}}           after every event; see runtime.View
//	{"type":"notify", "message":"…"}
//	{"type":"dialog", "id":3, "kind":"ask"|"confirm", "prompt":"…"}
//	{"type":"error",  "message":"…"}
//	{"type":"editor", "editor":{"available":true, "editing":true, "by":"Ada"}}   lock state, to every tab
//	{"type":"edited", "outcome":{…}}        see edit.Outcome
//	{"type":"script", "script":{"path":"…", "text":"…"}}
//
// After an edit every tab receives a fresh view.
//
// Scripts run on the server. While a script waits for a dialog answer the
// session processes nothing else; answers are read by a separate goroutine.
package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"sync"

	"github.com/coder/websocket"

	"github.com/richardwooding/elmsley/internal/edit"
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
	// Editor, if set, lets browsers edit the stack.
	Editor *edit.Editor
}

// Server serves one stack.
type Server struct {
	rt   *runtime.Runtime
	opts Options
	mux  *http.ServeMux

	mu    sync.Mutex
	conns map[*conn]bool
}

// New returns a server for rt.
func New(rt *runtime.Runtime, opts Options) *Server {
	s := &Server{rt: rt, opts: opts, mux: http.NewServeMux(), conns: map[*conn]bool{}}
	s.mux.HandleFunc("GET /ws", s.serveWS)
	s.mux.Handle("GET /", http.FileServerFS(opts.Assets))
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.mux.ServeHTTP(w, r) }

// inMsg is any message from the browser.
type inMsg struct {
	Type  string   `json:"type"`
	Op    *edit.Op `json:"op,omitempty"`
	Part  string   `json:"part,omitempty"`
	Value any      `json:"value,omitempty"`
	Dir   string   `json:"dir,omitempty"`
	Card  string   `json:"card,omitempty"`
	ID    int      `json:"id,omitempty"`
	OK    bool     `json:"ok,omitempty"`
}

// outMsg is any message to the browser.
type outMsg struct {
	Type    string        `json:"type"`
	View    *runtime.View `json:"view,omitempty"`
	Message string        `json:"message,omitempty"`
	ID      int           `json:"id,omitempty"`
	Kind    string        `json:"kind,omitempty"`
	Prompt  string        `json:"prompt,omitempty"`
	Editor  *editorState  `json:"editor,omitempty"`
	Outcome *edit.Outcome `json:"outcome,omitempty"`
	Script  *scriptText   `json:"script,omitempty"`
}

type editorState struct {
	Available bool   `json:"available"`
	Editing   bool   `json:"editing"` // this tab holds the lock
	By        string `json:"by,omitempty"`
}

type scriptText struct {
	Path string `json:"path"`
	Text string `json:"text"`
}

func (s *Server) serveWS(w http.ResponseWriter, r *http.Request) {
	ws, err := websocket.Accept(w, r, nil) // rejects cross-origin requests
	if err != nil {
		return
	}
	defer ws.CloseNow()

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	c := &conn{ws: ws, id: newID(), events: make(chan inMsg, 64), refresh: make(chan struct{}, 1), answers: map[int]chan inMsg{}}
	go func() {
		c.read(ctx)
		cancel()
	}()

	var user *interp.Record
	if s.opts.User != nil {
		user = s.opts.User(r)
	}
	c.name = "Someone"
	if user != nil {
		if n, ok := user.Get("name").(interp.Text); ok && n != "" {
			c.name = string(n)
		}
	}
	s.mu.Lock()
	s.conns[c] = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.conns, c)
		s.mu.Unlock()
		if s.opts.Editor != nil && s.opts.Editor.Holder() != "" {
			s.opts.Editor.Unlock(c.id)
			s.broadcastEditor(context.Background())
		}
	}()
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
	c.send(ctx, outMsg{Type: "editor", Editor: s.editorState(c)})

	for {
		select {
		case <-ctx.Done():
			return
		case <-c.refresh:
			c.sendView(ctx, sess)
		case m := <-c.events:
			var err error
			switch m.Type {
			case "editStart", "editStop", "edit", "script":
				err = s.handleEdit(ctx, c, m)
			default:
				err = handle(ctx, sess, m)
			}
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				c.send(ctx, outMsg{Type: "error", Message: err.Error()})
			}
			c.sendView(ctx, sess)
		}
	}
}

// handleEdit handles the editing messages.
func (s *Server) handleEdit(ctx context.Context, c *conn, m inMsg) error {
	ed := s.opts.Editor
	if ed == nil {
		return errors.New("editing is not enabled on this server")
	}
	switch m.Type {
	case "editStart":
		if err := ed.Lock(c.id, c.name); err != nil {
			return err
		}
		s.broadcastEditor(ctx)
		// Start with the stack's current diagnostics.
		diags, err := ed.Check()
		if err != nil {
			return err
		}
		return c.send(ctx, outMsg{Type: "edited", Outcome: &edit.Outcome{Diagnostics: diags}})
	case "editStop":
		ed.Unlock(c.id)
		s.broadcastEditor(ctx)
		return nil
	}
	if m.Op == nil {
		return errors.New("missing op")
	}
	if m.Type == "script" {
		text, path, err := ed.Script(*m.Op)
		if err != nil {
			return err
		}
		return c.send(ctx, outMsg{Type: "script", Script: &scriptText{Path: path, Text: text}})
	}
	out, err := ed.Apply(c.id, *m.Op)
	if err != nil {
		return err
	}
	c.send(ctx, outMsg{Type: "edited", Outcome: &out})
	s.refreshOthers(c)
	return nil
}

func (s *Server) editorState(c *conn) *editorState {
	if s.opts.Editor == nil {
		return &editorState{}
	}
	return &editorState{Available: true, By: s.opts.Editor.Holder(), Editing: s.opts.Editor.HeldBy(c.id)}
}

// broadcastEditor tells every tab who is editing.
func (s *Server) broadcastEditor(ctx context.Context) {
	for _, c := range s.connList() {
		c.send(ctx, outMsg{Type: "editor", Editor: s.editorState(c)})
	}
}

// refreshOthers asks every tab but one to send a fresh view; the editing
// tab gets its own after the edit.
func (s *Server) refreshOthers(except *conn) {
	for _, c := range s.connList() {
		if c == except {
			continue
		}
		select {
		case c.refresh <- struct{}{}:
		default: // a refresh is already pending
		}
	}
}

func (s *Server) connList() []*conn {
	s.mu.Lock()
	defer s.mu.Unlock()
	list := make([]*conn, 0, len(s.conns))
	for c := range s.conns {
		list = append(list, c)
	}
	return list
}

func newID() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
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
	id      string // identifies the tab to the editor lock
	name    string // the user's name, shown to others while editing
	writeMu sync.Mutex
	events  chan inMsg
	refresh chan struct{}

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
