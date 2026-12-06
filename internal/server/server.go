// Package server serves a running stack to browsers, and to AI agents at
// /mcp when Options.MCP is set (see package mcp; agents authenticate with
// bearer tokens, and nothing below applies to them).
//
// The page and its assets are static; everything else happens over one
// WebSocket per browser tab, which gets its own runtime.Session. Messages are
// JSON objects with a "type".
//
// Browser to server:
//
//	{"type":"click",  "part":"approve"}
//	{"type":"click",  "part":"pending", "row":0}   a table row, counting from 0
//	{"type":"change", "part":"amount", "value":"150"}
//	{"type":"go",     "dir":"next"}          next | previous | first | last
//	{"type":"go",     "card":"dashboard"}    a card, or a bound background's ID
//	{"type":"go",     "card":"refund-request", "key":"4"}   that record (key as text)
//	{"type":"search", "text":"grace"}       find cards and records; answered by results
//	{"type":"save"} {"type":"revert"} {"type":"new"} {"type":"delete"}
//	{"type":"answer", "id":3, "ok":true, "value":"text"}   reply to a dialog
//
// Editing (when the server has an editor; see edit.Op for operations):
//
//	{"type":"editStart"} {"type":"editStop"}
//	{"type":"edit",   "op":{"op":"updatePart", "card":"dashboard", "part":"refresh", "set":{"row":3}}}
//	{"type":"script", "op":{"card":"dashboard", "part":"refresh"}}   fetch a script to edit
//	{"type":"undo"} {"type":"redo"}         this tab's own edits
//	{"type":"edit", "op":{"op":"addAsset", "name":"ship.png", "data":"<base64>"}}   upload a picture
//	{"type":"exportApp", "platform":"darwin-universal"}   make a desktop app (needs the edit lock
//	                                        and a server with players); answered by download
//
// AI (when the server has an AI client):
//
//	{"type":"aiAuthor", "request":"Add an export button", "focus":{"card":"dashboard"}}   needs the edit lock
//	{"type":"aiApply", "ops":[…]}            apply the proposal's edits as reviewed (needs the edit lock)
//	{"type":"aiCancel"}  {"type":"aiApply"}  {"type":"aiDiscard"}
//	{"type":"aiScript", "mode":"explain"|"fix", "op":{…script target…}, "text":"…", "instruction":"…"}
//
// Server to browser:
//
//	{"type":"view",   "view":{…}}           after every event; see runtime.View (hidden
//	                                        parts are emptied unless this tab is editing)
//	{"type":"notify", "message":"…"}
//	{"type":"results", "text":"grace", "results":[{"card":"refund-request","key":"2","title":"…","detail":"…"}]}
//	{"type":"dialog", "id":3, "kind":"ask"|"confirm", "prompt":"…"}
//	{"type":"error",  "message":"…"}
//	{"type":"editor", "editor":{"available":true, "editing":true, "by":"Ada"}}   lock state, to every tab
//	{"type":"edited", "outcome":{…}}        see edit.Outcome
//	{"type":"script", "script":{"path":"…", "text":"…"}}
//	{"type":"download", "url":"/export/<token>", "name":"Calculator-macOS.zip"}   fetch once, within 2 minutes
//	{"type":"aiStep", "message":"Add button \"Export\" to card dashboard"}   progress
//	{"type":"aiText", "message":"I'll add"}  the agent's notes as it writes them, in pieces
//	{"type":"aiPreview", "view":{…}, "changed":["export"]}   the AI's working copy after each of its
//	                                        edits, at the card it is working on; nothing is saved
//	{"type":"aiProposal", "proposal":{…}}   see ai.Proposal; null once applied or discarded
//	{"type":"aiResult", "explanation":"…", "usage":{…}} or {"type":"aiResult", "fix":{"script":"…", "summary":"…", "usage":{…}}}
//	                                        usage: see ai.Usage (also in aiProposal)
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
	"mime"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/richardwooding/elmsley/internal/ai"
	"github.com/richardwooding/elmsley/internal/bundle"
	"github.com/richardwooding/elmsley/internal/edit"
	"github.com/richardwooding/elmsley/internal/patter/ast"
	"github.com/richardwooding/elmsley/internal/patter/interp"
	"github.com/richardwooding/elmsley/internal/runtime"
	"github.com/richardwooding/elmsley/internal/stack"
)

// Options configures a Server.
type Options struct {
	// Assets holds index.html and the files it loads.
	Assets fs.FS
	// User returns what `the user` is for a new connection.
	User func(r *http.Request) *interp.Record
	// Editor, if set, lets browsers edit the stack.
	Editor *edit.Editor
	// AI, if set (with Editor), offers the authoring agent and script copilot.
	AI *ai.Client
	// MCP, if set, serves agents at /mcp (see mcp.NewHTTPHandler).
	MCP http.Handler
	// Players, if set (with Editor), lets the editor export the stack as a
	// desktop app (see package bundle).
	Players *bundle.Players
}

// Server serves one stack.
type Server struct {
	rt   *runtime.Runtime
	opts Options
	mux  *http.ServeMux

	mu        sync.Mutex
	conns     map[*conn]bool
	downloads map[string]download // exported apps waiting to be fetched, by token
}

// download is an exported app waiting for its one fetch.
type download struct {
	name    string
	data    []byte
	expires time.Time
}

// downloadTTL is how long an exported app waits to be fetched.
const downloadTTL = 2 * time.Minute

// New returns a server for rt.
func New(rt *runtime.Runtime, opts Options) *Server {
	s := &Server{rt: rt, opts: opts, mux: http.NewServeMux(), conns: map[*conn]bool{}, downloads: map[string]download{}}
	s.mux.HandleFunc("GET /ws", s.serveWS)
	if opts.MCP != nil {
		for _, method := range []string{"GET", "POST", "DELETE"} {
			s.mux.Handle(method+" /mcp", opts.MCP)
		}
	}
	s.mux.HandleFunc("GET /assets/{path...}", s.serveAsset)
	s.mux.HandleFunc("GET /export/{token}", s.serveExport)
	s.mux.Handle("GET /", http.FileServerFS(opts.Assets))
	return s
}

// svgPolicy replaces contentPolicy for SVG assets: an SVG is a document that
// can hold scripts, so it is served sandboxed, with nothing it may load.
const svgPolicy = "sandbox; default-src 'none'; img-src data:; style-src 'unsafe-inline'"

// serveAsset serves a file from the stack's assets/ directory: images that
// image parts show. Only listed types are served, paths cannot leave
// assets/, and browsers revalidate (the file may change with an edit).
func (s *Server) serveAsset(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("path")
	typ := stack.AssetType(name)
	f, err := s.rt.Stack().OpenAsset(name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.IsDir() {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Content-Type", typ)
	h.Set("Cache-Control", "no-cache")
	if typ == "image/svg+xml" {
		h.Set("Content-Security-Policy", svgPolicy)
	}
	http.ServeContent(w, r, "", info.ModTime(), f)
}

// contentPolicy is the Content-Security-Policy of every response. The client
// is one script and one stylesheet from this server, so nothing inline runs.
// Pictures and media may come from the stack (self) or any https: site, as
// image parts allow; embeds frame http: and https: pages, as their url may
// be (sandboxed by the client);
// and no other site may frame Elmsley.
const contentPolicy = "default-src 'self'; script-src 'self'; style-src 'self'; " +
	"img-src 'self' https: data:; media-src 'self' https:; frame-src http: https:; " +
	"connect-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Security-Policy", contentPolicy)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	s.mux.ServeHTTP(w, r)
}

// inMsg is any message from the browser.
type inMsg struct {
	Type        string    `json:"type"`
	Op          *edit.Op  `json:"op,omitempty"`
	Ops         []edit.Op `json:"ops,omitempty"` // aiApply: the proposal's edits, as reviewed
	Request     string    `json:"request,omitempty"`
	Focus       *ai.Focus `json:"focus,omitempty"`
	Mode        string    `json:"mode,omitempty"`
	Text        string    `json:"text,omitempty"`
	Instruction string    `json:"instruction,omitempty"`
	Part        string    `json:"part,omitempty"`
	Row         *int      `json:"row,omitempty"`
	Value       any       `json:"value,omitempty"`
	Dir         string    `json:"dir,omitempty"`
	Card        string    `json:"card,omitempty"`
	Key         string    `json:"key,omitempty"`      // go: a record of the background named by card
	Platform    string    `json:"platform,omitempty"` // exportApp
	ID          int       `json:"id,omitempty"`
	OK          bool      `json:"ok,omitempty"`
}

// outMsg is any message to the browser.
type outMsg struct {
	Type    string          `json:"type"`
	View    *runtime.View   `json:"view,omitempty"`
	Message string          `json:"message,omitempty"`
	ID      int             `json:"id,omitempty"`
	Kind    string          `json:"kind,omitempty"`
	Prompt  string          `json:"prompt,omitempty"`
	Editor  *editorState    `json:"editor,omitempty"`
	Outcome *edit.Outcome   `json:"outcome,omitempty"`
	Script  *scriptText     `json:"script,omitempty"`
	Results []runtime.Match `json:"results,omitempty"`
	Text    string          `json:"text,omitempty"`    // results: the search they answer
	URL     string          `json:"url,omitempty"`     // download
	Changed []string        `json:"changed,omitempty"` // aiPreview: the parts just added or changed
	Name    string          `json:"name,omitempty"`    // download: the file's name

	Proposal    *ai.Proposal `json:"proposal"`
	Explanation string       `json:"explanation,omitempty"`
	Usage       *ai.Usage    `json:"usage,omitempty"`
	Fix         *ai.Fix      `json:"fix,omitempty"`
}

// MarshalJSON leaves out "proposal" except on aiProposal messages, where
// null is meaningful (the proposal was applied or discarded).
func (m outMsg) MarshalJSON() ([]byte, error) {
	type plain outMsg
	data, err := json.Marshal(plain(m))
	if err != nil || m.Type == "aiProposal" {
		return data, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return nil, err
	}
	delete(fields, "proposal")
	return json.Marshal(fields)
}

type editorState struct {
	Available bool   `json:"available"`
	AI        bool   `json:"ai"`      // the AI features are on
	Editing   bool   `json:"editing"` // this tab holds the lock
	By        string `json:"by,omitempty"`
	// Export lists the platforms the stack can be exported for, the first
	// being this computer's, when the server has players.
	Export []exportPlatform `json:"export,omitempty"`
}

type exportPlatform struct {
	ID   string `json:"id"`
	Name string `json:"name"`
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
	if s.opts.Editor != nil {
		// Editing sends files (up to edit.MaxMediaSize, base64 in JSON).
		ws.SetReadLimit(edit.MaxMediaSize*4/3 + 1<<20)
	}
	defer ws.CloseNow()

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	c := &conn{ws: ws, id: newID(), editor: s.opts.Editor, events: make(chan inMsg, 64), refresh: make(chan struct{}, 1), answers: map[int]chan inMsg{}}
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
	c.user = user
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
			case "editStart", "editStop", "edit", "script", "undo", "redo":
				err = s.handleEdit(ctx, c, m)
			case "aiAuthor", "aiApply", "aiDiscard", "aiScript":
				err = s.handleAI(ctx, c, m)
			case "exportApp":
				err = s.exportApp(ctx, c, m.Platform)
			case "search":
				// Answered on its own: the view hasn't changed.
				ms, err := sess.Search(ctx, m.Text, 12)
				if err != nil {
					c.send(ctx, outMsg{Type: "error", Message: err.Error()})
				} else {
					c.send(ctx, outMsg{Type: "results", Results: ms, Text: m.Text})
				}
				continue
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
		out := edit.Outcome{Diagnostics: diags}
		out.Undo, out.Redo = ed.History(c.id)
		return c.send(ctx, outMsg{Type: "edited", Outcome: &out})
	case "editStop":
		ed.Unlock(c.id)
		s.broadcastEditor(ctx)
		return nil
	case "undo", "redo":
		step := ed.Undo
		if m.Type == "redo" {
			step = ed.Redo
		}
		out, err := step(c.id)
		if err != nil {
			return err
		}
		c.send(ctx, outMsg{Type: "edited", Outcome: &out})
		s.refreshOthers(c)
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

// exportApp makes a desktop app of the stack in the background (fetching a
// player can take a while) and tells the tab where to download it.
func (s *Server) exportApp(ctx context.Context, c *conn, platform string) error {
	ed := s.opts.Editor
	if ed == nil || s.opts.Players == nil {
		return errors.New("exporting apps is not enabled on this server")
	}
	if !ed.HeldBy(c.id) {
		return edit.ErrNotEditing
	}
	if !bundle.ValidPlatform(platform) {
		return fmt.Errorf("there is no player for %q", platform)
	}
	go func() {
		name, data, err := bundle.Build(ctx, ed.Dir(), platform, s.opts.Players)
		if err != nil {
			c.send(ctx, outMsg{Type: "error", Message: err.Error()})
			return
		}
		token := newID()
		s.mu.Lock()
		now := time.Now()
		for t, d := range s.downloads {
			if now.After(d.expires) {
				delete(s.downloads, t)
			}
		}
		s.downloads[token] = download{name: name, data: data, expires: now.Add(downloadTTL)}
		s.mu.Unlock()
		c.send(ctx, outMsg{Type: "download", URL: "/export/" + token, Name: name})
	}()
	return nil
}

// serveExport hands over an exported app, once.
func (s *Server) serveExport(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	s.mu.Lock()
	d, ok := s.downloads[token]
	delete(s.downloads, token)
	s.mu.Unlock()
	if !ok || time.Now().After(d.expires) {
		http.Error(w, "This download has expired; export the app again.", http.StatusNotFound)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": d.name}))
	h.Set("Content-Length", strconv.Itoa(len(d.data)))
	h.Set("Cache-Control", "no-store")
	w.Write(d.data)
}

// handleAI handles the AI messages.
func (s *Server) handleAI(ctx context.Context, c *conn, m inMsg) error {
	ed, model := s.opts.Editor, s.opts.AI
	if ed == nil || model == nil {
		return errors.New("the AI features are not enabled on this server")
	}
	switch m.Type {
	case "aiAuthor":
		if !ed.HeldBy(c.id) {
			return edit.ErrNotEditing
		}
		if strings.TrimSpace(m.Request) == "" {
			return errors.New("say what you would like built or changed")
		}
		actx, cancel := context.WithCancel(ctx)
		c.mu.Lock()
		c.aiCancel = cancel
		c.mu.Unlock()
		defer func() {
			cancel()
			c.mu.Lock()
			c.aiCancel = nil
			c.mu.Unlock()
		}()
		focus := ai.Focus{}
		if m.Focus != nil {
			focus = *m.Focus
		}
		preview := &previewer{c: c, target: focus.Card}
		if preview.target == "" {
			preview.target = focus.Background
		}
		p, err := model.AuthorWithProgress(actx, ed.Dir(), m.Request, focus, ai.Progress{
			Step:   func(step string) { c.send(ctx, outMsg{Type: "aiStep", Message: step}) },
			Text:   func(text string) { c.send(ctx, outMsg{Type: "aiText", Message: text}) },
			Change: func(s *stack.Stack, op edit.Op, res edit.Result) { preview.change(ctx, s, op, res) },
		})
		if err != nil {
			if errors.Is(err, context.Canceled) && ctx.Err() == nil {
				return errors.New("stopped")
			}
			return err
		}
		c.proposal = p
		return c.send(ctx, outMsg{Type: "aiProposal", Proposal: p})

	case "aiApply":
		// The tab sends the edits it showed, so a proposal can be applied
		// after a reconnect, which starts a new connection without it.
		ops := m.Ops
		if len(ops) == 0 && c.proposal != nil {
			ops = c.proposal.Ops
		}
		if len(ops) == 0 {
			return errors.New("there is no proposal to apply")
		}
		out, err := ed.ApplyAll(c.id, ops)
		if err != nil {
			return err
		}
		c.proposal = nil
		c.send(ctx, outMsg{Type: "aiProposal"})
		c.send(ctx, outMsg{Type: "edited", Outcome: &out})
		s.refreshOthers(c)
		return nil

	case "aiDiscard":
		c.proposal = nil
		return c.send(ctx, outMsg{Type: "aiProposal"})

	case "aiScript":
		if m.Op == nil {
			return errors.New("missing op")
		}
		sc, err := scriptContext(ed, *m.Op, m.Text)
		if err != nil {
			return err
		}
		switch m.Mode {
		case "explain":
			text, usage, err := model.Explain(ctx, sc)
			if err != nil {
				return err
			}
			return c.send(ctx, outMsg{Type: "aiResult", Explanation: text, Usage: &usage})
		case "fix":
			fix, err := model.Fix(ctx, sc, m.Instruction)
			if err != nil {
				return err
			}
			return c.send(ctx, outMsg{Type: "aiResult", Fix: fix})
		}
		return fmt.Errorf("unknown mode %q", m.Mode)
	}
	return nil
}

// scriptContext describes a script as it stands in the editor, saved or
// not: the checker runs over a copy of the stack holding the unsaved text.
func scriptContext(ed *edit.Editor, target edit.Op, text string) (ai.ScriptContext, error) {
	_, path, err := ed.Script(target)
	if err != nil {
		return ai.ScriptContext{}, err
	}
	st, err := stack.Load(ed.Dir())
	if err != nil {
		return ai.ScriptContext{}, err
	}
	op := target
	op.Op, op.Script = "setScript", &text
	if _, err := edit.Apply(st, op); err != nil {
		return ai.ScriptContext{}, err
	}
	return ai.ScriptContext{Path: path, Source: text, Diagnostics: edit.Diagnose(st), Stack: st}, nil
}

func (s *Server) editorState(c *conn) *editorState {
	if s.opts.Editor == nil {
		return &editorState{}
	}
	st := &editorState{Available: true, AI: s.opts.AI != nil, By: s.opts.Editor.Holder(), Editing: s.opts.Editor.HeldBy(c.id)}
	if s.opts.Players != nil {
		for _, p := range bundle.Platforms {
			st.Export = append(st.Export, exportPlatform{ID: p, Name: bundle.PlatformNames[p]})
		}
	}
	return st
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

// CloseSessions closes every browser's connection, saying the server is
// going away; browsers reconnect when it is back, at the card they were on.
// http.Server.Shutdown does not close WebSockets, so serve calls this first.
func (s *Server) CloseSessions() {
	for _, c := range s.connList() {
		c.ws.Close(websocket.StatusGoingAway, "the server is stopping")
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
		if m.Row != nil {
			return sess.ClickRow(ctx, m.Part, *m.Row)
		}
		return sess.Event(ctx, m.Part, "click")
	case "change":
		return sess.Change(ctx, m.Part, m.Value)
	case "go":
		if m.Card != "" && m.Key != "" {
			return sess.GoToRecordKey(ctx, m.Card, m.Key)
		}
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
	id      string         // identifies the tab to the editor lock
	name    string         // the user's name, shown to others while editing
	user    *interp.Record // `the user`, for previews of the AI's work too
	editor  *edit.Editor   // nil when editing is off; holding its lock shows hidden parts
	writeMu sync.Mutex
	events  chan inMsg
	refresh chan struct{}

	mu       sync.Mutex
	nextID   int
	answers  map[int]chan inMsg // dialogs waiting for an answer
	aiCancel func()             // stops the running AI request, if any

	proposal *ai.Proposal // the AI's latest proposal; used only by the processing goroutine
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
		if m.Type == "aiCancel" {
			c.mu.Lock()
			if c.aiCancel != nil {
				c.aiCancel()
			}
			c.mu.Unlock()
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
	if c.editor == nil || !c.editor.HeldBy(c.id) {
		v.ForBrowsing()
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
