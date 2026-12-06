package ai

import (
	"context"
	"encoding/json"
	"github.com/anthropics/anthropic-sdk-go/v2"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/richardwooding/elmsley/internal/ai/aitest"
	"github.com/richardwooding/elmsley/internal/edit"
	"github.com/richardwooding/elmsley/internal/patter/ast"
	"github.com/richardwooding/elmsley/internal/patter/interp"
	"github.com/richardwooding/elmsley/internal/patter/parser"
	"github.com/richardwooding/elmsley/internal/runtime"
	"github.com/richardwooding/elmsley/internal/stack"
)

var ctx = context.Background()

// fakeAPI plays the Messages API: it returns scripted replies in order and
// records each request body.
type fakeAPI struct {
	mu       sync.Mutex
	replies  []reply
	requests []map[string]any
	headers  []http.Header
}

type reply struct {
	status int
	body   string
}

func message(stop string, content ...string) reply {
	return reply{200, `{"id":"msg_x","type":"message","role":"assistant","model":"claude-opus-5-5","content":[` +
		strings.Join(content, ",") + `],"stop_reason":"` + stop + `","stop_sequence":null,"usage":{"input_tokens":10,"output_tokens":5}}`}
}

func textBlock(s string) string {
	b, _ := json.Marshal(s)
	return `{"type":"text","text":` + string(b) + `}`
}

func toolUse(id, name string, input any) string {
	b, _ := json.Marshal(input)
	return `{"type":"tool_use","id":"` + id + `","name":"` + name + `","input":` + string(b) + `}`
}

func (f *fakeAPI) start(t *testing.T) *Client {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req map[string]any
		json.Unmarshal(body, &req)
		f.mu.Lock()
		f.requests = append(f.requests, req)
		f.headers = append(f.headers, r.Header.Clone())
		var rep reply
		if len(f.replies) > 0 {
			rep, f.replies = f.replies[0], f.replies[1:]
		} else {
			rep = reply{500, `{"type":"error","error":{"type":"api_error","message":"no more scripted replies"}}`}
		}
		f.mu.Unlock()
		aitest.Reply(w, body, rep.status, rep.body)
	}))
	t.Cleanup(ts.Close)
	return New(Config{APIKey: "test-key", BaseURL: ts.URL})
}

func parseType(t *testing.T, src string) ast.Type {
	t.Helper()
	x, errs := parser.ParseExpr([]byte(`x is a ` + src))
	if len(errs) > 0 {
		t.Fatalf("parse %q: %v", src, errs)
	}
	return x.(*ast.TypeTest).Type
}

func jsonOf(v any) string { b, _ := json.Marshal(v); return string(b) }

func TestTypeSchema(t *testing.T) {
	tests := []struct {
		typ, schema string
		viaText     bool
	}{
		{"text", `{"type":"string"}`, false},
		{"number", `{"type":"number"}`, false},
		{"boolean", `{"type":"boolean"}`, false},
		{"date", `{"description":"a date as YYYY-MM-DD","type":"string"}`, false},
		{"list of number", `{"items":{"type":"number"},"type":"array"}`, false},
		{`one of ["low", "high", -1]`, `{"enum":["low","high",-1]}`, false},
		{"{name: text, due: date}", `{"additionalProperties":false,"properties":{"due":{"description":"a date as YYYY-MM-DD","type":"string"},"name":{"type":"string"}},"required":["name","due"],"type":"object"}`, false},
		{"record", `{"description":"a JSON value","type":"string"}`, true},
		{"any", `{"description":"a JSON value","type":"string"}`, true},
		{"list of {a: record}", `{"description":"a JSON value","type":"string"}`, true},
	}
	for _, tt := range tests {
		schema, viaText := TypeSchema(parseType(t, tt.typ))
		if jsonOf(schema) != tt.schema || viaText != tt.viaText {
			t.Errorf("%s: got %s %v, want %s %v", tt.typ, jsonOf(schema), viaText, tt.schema, tt.viaText)
		}
	}
	if s, _ := TypeSchema(nil); jsonOf(s) != `{"type":"string"}` {
		t.Errorf("no type: %s", jsonOf(s))
	}
}

func TestAsk(t *testing.T) {
	f := &fakeAPI{replies: []reply{
		message("end_turn", textBlock(`{"answer":"high"}`)),
		message("end_turn", textBlock(`{"answer":{"name":"Renew","due":"2026-12-01"}}`)),
		message("end_turn", textBlock(`{"answer":"{\"a\": [1, null]}"}`)),
		message("end_turn", textBlock(`{"answer":"just text"}`)),
	}}
	c := f.start(t)

	v, err := c.Ask(ctx, "Rate the risk", interp.NewRecord().Set("amount", interp.Number(900)), parseType(t, `one of ["low", "high"]`))
	if err != nil || v != interp.Text("high") {
		t.Fatalf("one of: %v %v", v, err)
	}
	req := f.requests[0]
	if req["model"] != "claude-opus-5-5" || req["fallbacks"] != "default" {
		t.Errorf("model/fallbacks = %v / %v", req["model"], req["fallbacks"])
	}
	if !strings.Contains(f.headers[0].Get("anthropic-beta"), "server-side-fallback-2026-07-01") {
		t.Errorf("beta header = %q", f.headers[0].Get("anthropic-beta"))
	}
	oc := req["output_config"].(map[string]any)
	if oc["effort"] != "low" || jsonOf(oc["format"]) != `{"schema":{"additionalProperties":false,"properties":{"answer":{"enum":["low","high"]}},"required":["answer"],"type":"object"},"type":"json_schema"}` {
		t.Errorf("output_config = %s", jsonOf(oc))
	}
	if user := jsonOf(req["messages"]); !strings.Contains(user, `Rate the risk\n\nContext (JSON):\n{\"amount\":900}`) {
		t.Errorf("messages = %s", user)
	}

	v, err = c.Ask(ctx, "Next task", interp.Empty{}, parseType(t, "{name: text, due: date}"))
	if err != nil {
		t.Fatal(err)
	}
	if d, ok := v.(*interp.Record).Get("due").(interp.Date); !ok || !d.DateOnly || interp.FormatText(d) != "2026-12-01" {
		t.Errorf("shape: %s", interp.FormatText(v))
	}
	if strings.Contains(jsonOf(f.requests[1]["messages"]), "Context") {
		t.Error("empty context should not be sent")
	}

	v, err = c.Ask(ctx, "Data", interp.Empty{}, parseType(t, "record"))
	if err != nil || interp.FormatText(v) != `{"a":[1,null]}` {
		t.Errorf("record via text: %s %v", interp.FormatText(v), err)
	}
	v, err = c.Ask(ctx, "Say something", interp.Empty{}, nil)
	if err != nil || v != interp.Text("just text") {
		t.Errorf("text: %v %v", v, err)
	}
}

func TestAskErrors(t *testing.T) {
	tests := []struct {
		reply reply
		as    string
		want  string
	}{
		{message("end_turn", textBlock(`not json`)), "", "not valid JSON"},
		{message("end_turn", textBlock(`{"answer": 3}`)), "record", "not JSON text"},
		{message("end_turn", textBlock(`{"answer": "{oops"}`)), "record", "not valid JSON"},
		{message("refusal", textBlock("")), "", "the AI declined this request"},
		{message("max_tokens", textBlock(`{"answer":"`)), "", "cut off"},
		{reply{401, `{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`}, "", "API key is missing or not allowed"},
		{reply{404, `{"type":"error","error":{"type":"not_found_error","message":"model"}}`}, "", "model was not found"},
		{reply{400, `{"type":"error","error":{"type":"invalid_request_error","message":"bad"}}`}, "", "AI request failed"},
	}
	for _, tt := range tests {
		f := &fakeAPI{replies: []reply{tt.reply}}
		c := f.start(t)
		var typ ast.Type
		if tt.as != "" {
			typ = parseType(t, tt.as)
		}
		_, err := c.Ask(ctx, "q", interp.Empty{}, typ)
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: got %v, want %q", tt.reply.body, err, tt.want)
		}
	}
}

// copyExample copies the refunds example to a temp directory.
func copyExample(t *testing.T) string {
	t.Helper()
	src := "../../examples/refunds"
	dir := t.TempDir()
	filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(src, path)
		data, _ := os.ReadFile(path)
		os.MkdirAll(filepath.Dir(filepath.Join(dir, rel)), 0o755)
		return os.WriteFile(filepath.Join(dir, rel), data, 0o644)
	})
	return dir
}

func TestAuthor(t *testing.T) {
	dir := copyExample(t)
	before, _ := os.ReadFile(filepath.Join(dir, "cards/dashboard/card.yaml"))

	f := &fakeAPI{replies: []reply{
		message("tool_use",
			textBlock("I'll add an export button."),
			toolUse("t1", "read_script", map[string]any{"card": "dashboard", "background": "", "part": ""}),
			toolUse("t2", "edit", map[string]any{"op": map[string]any{"op": "addPart", "card": "dashboard", "part": "export", "set": map[string]any{"kind": "button", "label": "Export", "row": 10, "col": 1, "span": 2}}}),
		),
		message("tool_use",
			toolUse("t3", "edit", map[string]any{"op": map[string]any{"op": "setScript", "card": "dashboard", "part": "export", "script": "on click\n  notify nope\nend click\n"}}),
			toolUse("t4", "check", map[string]any{}),
		),
		message("tool_use",
			toolUse("t5", "edit", map[string]any{"op": map[string]any{"op": "updatePart", "card": "dashboard", "part": "export", "set": map[string]any{"span": 40}}}),
			toolUse("t6", "edit", map[string]any{"op": map[string]any{"op": "setScript", "card": "dashboard", "part": "export", "script": "on click\n  notify \"Exported\"\nend click\n"}}),
			toolUse("t7", "describe_stack", map[string]any{}),
			toolUse("t8", "frobnicate", map[string]any{}),
		),
		message("end_turn", textBlock("Added an Export button to the dashboard that confirms the export.")),
	}}
	c := f.start(t)

	var steps []string
	var notes string
	p, err := c.Author(ctx, dir, "Add an export button", Focus{Card: "dashboard"}, func(s string) { steps = append(steps, s) }, func(s string) { notes += s })
	if err != nil {
		t.Fatal(err)
	}
	if p.Summary != "Added an Export button to the dashboard that confirms the export." {
		t.Errorf("summary = %q", p.Summary)
	}
	wantChanges := []string{
		`Add button "Export" to card dashboard`,
		"Write the script of part export on card dashboard",
		"Write the script of part export on card dashboard",
	}
	if strings.Join(p.Changes, "|") != strings.Join(wantChanges, "|") || len(p.Ops) != 3 {
		t.Errorf("changes = %q", p.Changes)
	}
	if len(p.Diagnostics) != 0 {
		t.Errorf("final diagnostics = %+v", p.Diagnostics)
	}
	wantSteps := "Reading the script of card dashboard|Add button \"Export\" to card dashboard|Write the script of part export on card dashboard|Checking the scripts|" +
		"Change part export on card dashboard: position or size|Write the script of part export on card dashboard|Looking at the stack"
	if strings.Join(steps, "|") != wantSteps {
		t.Errorf("steps = %q", strings.Join(steps, "|"))
	}
	// Turns stream; the agent's text arrives as it is written.
	if notes != "I'll add an export button."+p.Summary {
		t.Errorf("notes = %q", notes)
	}
	if f.requests[0]["stream"] != true || f.requests[0]["max_tokens"] != 64000.0 {
		t.Errorf("stream = %v, max_tokens = %v", f.requests[0]["stream"], f.requests[0]["max_tokens"])
	}
	for _, tl := range f.requests[0]["tools"].([]any) {
		// edit has too many optional properties to be strict.
		if tool := tl.(map[string]any); tool["eager_input_streaming"] != true || tool["strict"] != (tool["name"] != "edit") {
			t.Errorf("tool %v: eager_input_streaming %v, strict %v", tool["name"], tool["eager_input_streaming"], tool["strict"])
		}
	}

	// What the model was told.
	first := f.requests[0]
	if !strings.Contains(jsonOf(first["system"]), "# Patter reference") || !strings.Contains(jsonOf(first["system"]), `"cache_control":{"type":"ephemeral"}`) {
		t.Error("system prompt should hold the cached Patter reference")
	}
	if user := jsonOf(first["messages"]); !strings.Contains(user, "Request: Add an export button") || !strings.Contains(user, `looking at card \"dashboard\"`) || !strings.Contains(user, `\"refund-request\"`) {
		t.Errorf("first message = %s", user)
	}
	if oc := first["output_config"].(map[string]any); oc["effort"] != "high" {
		t.Errorf("effort = %v", oc["effort"])
	}
	tools := jsonOf(first["tools"])
	if !strings.Contains(tools, `"name":"edit"`) || !strings.Contains(tools, `"strict":true`) || !strings.Contains(tools, `"additionalProperties":false`) {
		t.Errorf("tools = %s", tools)
	}
	// Tool results: the existing script, the check's findings, a refused
	// edit and an unknown tool flagged as errors.
	second := jsonOf(f.requests[1]["messages"])
	if !strings.Contains(second, "on openCard") {
		t.Error("read_script result missing")
	}
	third := jsonOf(f.requests[2]["messages"])
	if !strings.Contains(third, `nope is not set`) {
		t.Error("check result should report the script error")
	}
	fourth := jsonOf(f.requests[3]["messages"])
	if !strings.Contains(fourth, `edit refused: `) || !strings.Contains(fourth, `fall outside the 12-column grid`) || !strings.Contains(fourth, `unknown tool \"frobnicate\"`) || strings.Count(fourth, `"is_error":true`) != 2 {
		t.Errorf("fourth request = %s", fourth)
	}

	// Nothing was written to disk...
	after, _ := os.ReadFile(filepath.Join(dir, "cards/dashboard/card.yaml"))
	if string(before) != string(after) || exists(dir, "cards/dashboard/parts/export.pat") {
		t.Fatal("the agent must not write to disk")
	}
	// ...until the proposal is applied, all at once.
	s, _ := stack.Load(dir)
	rt, _ := runtime.New(s, runtime.NewMemStore(s))
	ed := edit.NewEditor(dir, rt)
	ed.Lock("a", "Ada")
	out, err := ed.ApplyAll("a", p.Ops)
	if err != nil || len(out.Diagnostics) != 0 {
		t.Fatalf("ApplyAll: %+v %v", out, err)
	}
	if src, _ := os.ReadFile(filepath.Join(dir, "cards/dashboard/parts/export.pat")); !strings.Contains(string(src), `notify "Exported"`) {
		t.Errorf("export.pat = %q", src)
	}
}

func exists(dir, rel string) bool {
	_, err := os.Stat(filepath.Join(dir, rel))
	return err == nil
}

// With eager input streaming the API does not check tool inputs, so the
// agent's tools refuse inputs the schema would not allow.
func TestAuthorStrictToolInput(t *testing.T) {
	dir := copyExample(t)
	f := &fakeAPI{replies: []reply{
		message("tool_use",
			toolUse("t1", "edit", map[string]any{"op": map[string]any{"op": "addCard", "name": "X", "colour": "red"}}),
			toolUse("t2", "edit", map[string]any{}),
		),
		message("end_turn", textBlock("Gave up.")),
	}}
	p, err := f.start(t).Author(ctx, dir, "x", Focus{}, nil, nil)
	if err != nil || len(p.Ops) != 0 {
		t.Fatalf("proposal %+v, %v", p, err)
	}
	results := jsonOf(f.requests[1]["messages"])
	for _, want := range []string{`bad input: json: unknown field \"colour\"`, `bad input: op is required`} {
		if !strings.Contains(results, want) {
			t.Errorf("tool results lack %s:\n%s", want, results)
		}
	}
}

func TestAuthorSchemaOps(t *testing.T) {
	dir := copyExample(t)
	f := &fakeAPI{replies: []reply{
		message("tool_use",
			toolUse("t1", "edit", map[string]any{"op": map[string]any{"op": "addField", "background": "refund-request",
				"fieldSet": map[string]any{"name": "priority", "type": "text", "enum": []string{"low", "high"}}}}),
			toolUse("t2", "edit", map[string]any{"op": map[string]any{"op": "setSource", "name": "crm", "kind": "rest"}}),
		),
		message("end_turn", textBlock("Added a priority field and a crm source.")),
	}}
	p, err := f.start(t).Author(ctx, dir, "x", Focus{}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(p.Changes, "|"); got != "Add text field priority to background refund-request|Set source crm to rest" {
		t.Errorf("changes = %s", got)
	}
}

// The agent can change what AI agents may do over MCP (issue #22).
func TestAuthorMCPOps(t *testing.T) {
	dir := copyExample(t)
	f := &fakeAPI{replies: []reply{
		message("tool_use",
			toolUse("t1", "edit", map[string]any{"op": map[string]any{"op": "setAction", "card": "dashboard", "part": "refresh", "agents": true}}),
			toolUse("t2", "edit", map[string]any{"op": map[string]any{"op": "setMCP", "mcpSet": map[string]any{"records": "read"}}}),
		),
		message("tool_use", toolUse("t3", "describe_stack", map[string]any{})),
		message("end_turn", textBlock("Agents can now refresh the dashboard, and only read records.")),
	}}
	p, err := f.start(t).Author(ctx, dir, "x", Focus{}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(p.Changes, "|"); got != "Let agents press button refresh on card dashboard|Agents (MCP): records to read" {
		t.Errorf("changes = %s", got)
	}
	// describe_stack shows the working copy's mcp settings.
	last := jsonOf(f.requests[len(f.requests)-1]["messages"])
	if want := `\"mcp\":{\"records\":\"read\",\"actions\":[\"approve\",\"reject\",\"refresh\"]}`; !strings.Contains(last, want) {
		t.Errorf("describe_stack result lacks %s:\n%s", want, last)
	}
}

// The agent writes email templates, and sees them in the stack (issue #20).
func TestAuthorEmailOps(t *testing.T) {
	dir := copyExample(t)
	f := &fakeAPI{replies: []reply{
		message("tool_use", toolUse("t1", "edit", map[string]any{"op": map[string]any{"op": "setEmail", "name": "approved",
			"emailSet": map[string]any{"background": "refund-request", "subject": "Refund for order {{orderId}}", "body": "We refunded {{amount}}."}}})),
		message("tool_use", toolUse("t2", "edit", map[string]any{"op": map[string]any{"op": "setEmail", "name": "rejected",
			"emailSet": map[string]any{"background": "refund-request", "subject": "About order {{order}}", "body": "Sorry."}}})),
		message("tool_use", toolUse("t3", "describe_stack", map[string]any{})),
		message("end_turn", textBlock("Added an approval email.")),
	}}
	p, err := f.start(t).Author(ctx, dir, "x", Focus{}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(p.Changes, "|"); got != "Write email template approved" {
		t.Errorf("changes = %s", got)
	}
	last := jsonOf(f.requests[len(f.requests)-1]["messages"])
	for _, want := range []string{
		`background refund-request has no field \"order\"`, // the refused edit's result
		`\"emails\":[{\"name\":\"approved\"`,
	} {
		if !strings.Contains(last, want) {
			t.Errorf("conversation lacks %s:\n%s", want, last)
		}
	}
}

// The agent sees the stack's pictures and can show one (issue #41).
func TestAuthorImages(t *testing.T) {
	dir := copyExample(t)
	os.MkdirAll(filepath.Join(dir, "assets"), 0o755)
	os.WriteFile(filepath.Join(dir, "assets", "logo.svg"), []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`), 0o644)
	f := &fakeAPI{replies: []reply{
		message("tool_use", toolUse("t1", "edit", map[string]any{"op": map[string]any{"op": "addPart", "card": "dashboard",
			"set": map[string]any{"kind": "image", "label": "Logo", "props": map[string]any{"src": "assets/logo.svg", "alt": "The company logo"}}}})),
		message("end_turn", textBlock("Added the logo.")),
	}}
	p, err := f.start(t).Author(ctx, dir, "x", Focus{}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(p.Changes, "|"); got != `Add image "Logo" to card dashboard` {
		t.Errorf("changes = %s", got)
	}
	if first := jsonOf(f.requests[0]["messages"]); !strings.Contains(first, `\"assets\":[\"assets/logo.svg\"]`) {
		t.Errorf("the stack's pictures are not described:\n%s", first)
	}
}

func TestAuthorLimits(t *testing.T) {
	dir := copyExample(t)
	var replies []reply
	for i := 0; i < maxTurns; i++ {
		replies = append(replies, message("tool_use", toolUse("t", "describe_stack", map[string]any{})))
	}
	f := &fakeAPI{replies: replies}
	if _, err := f.start(t).Author(ctx, dir, "loop forever", Focus{}, nil, nil); err == nil || !strings.Contains(err.Error(), "too many steps") {
		t.Errorf("got %v", err)
	}

	// A broken stack is refused before any request.
	os.WriteFile(filepath.Join(dir, "stack.yaml"), []byte("nom: x\n"), 0o644)
	f = &fakeAPI{}
	if _, err := f.start(t).Author(ctx, dir, "x", Focus{}, nil, nil); err == nil || len(f.requests) != 0 {
		t.Errorf("broken stack: %v, %d requests", err, len(f.requests))
	}
}

func TestApplyAllIsAtomic(t *testing.T) {
	dir := copyExample(t)
	s, _ := stack.Load(dir)
	rt, _ := runtime.New(s, runtime.NewMemStore(s))
	ed := edit.NewEditor(dir, rt)
	ed.Lock("a", "Ada")
	kind := "button"
	_, err := ed.ApplyAll("a", []edit.Op{
		{Op: "addPart", Card: "dashboard", Part: "ok", Set: &edit.PartChanges{Kind: &kind}},
		{Op: "deletePart", Card: "dashboard", Part: "missing"},
	})
	if err == nil || !strings.Contains(err.Error(), "change 2 of 2 (deletePart)") {
		t.Fatalf("got %v", err)
	}
	if c, _ := stack.Load(dir); findPart(c.Card("dashboard").Parts, "ok") != nil {
		t.Error("a failed batch must change nothing")
	}
	if _, err := ed.ApplyAll("b", nil); err == nil {
		t.Error("ApplyAll needs the lock")
	}
}

func TestCopilot(t *testing.T) {
	dir := copyExample(t)
	s, _ := stack.Load(dir)
	sc := ScriptContext{
		Path:        "cards/dashboard/card.pat",
		Source:      "on openCard\n  notify nope\nend openCard\n",
		Diagnostics: []edit.Diagnostic{{File: "cards/dashboard/card.pat", Line: 2, Col: 10, Severity: "error", Message: "nope is not set"}, {File: "other.pat", Line: 1, Message: "elsewhere"}},
		Stack:       s,
	}
	f := &fakeAPI{replies: []reply{
		message("end_turn", textBlock("  It shows a note when the card opens. `nope` is never set.  ")),
		message("end_turn", textBlock(`{"script":"on openCard\n  notify \"hi\"\nend openCard","summary":"Replaced the unset variable with text."}`)),
		message("end_turn", textBlock(`{"script":"x","summary":"y"}`)),
		message("end_turn", textBlock(`nope`)),
	}}
	c := f.start(t)
	var reported []string
	c.onUsage = func(feature string, u Usage) { reported = append(reported, feature) }
	defer func() {
		if len(reported) < 2 || reported[0] != "explain" || reported[1] != "fix" {
			t.Errorf("usage reported for %v", reported)
		}
	}()

	explanation, usage, err := c.Explain(ctx, sc)
	if err != nil || explanation != "It shows a note when the card opens. `nope` is never set." {
		t.Errorf("explain = %q %v", explanation, err)
	}
	if usage.Requests != 1 || usage.InputTokens != 10 || usage.OutputTokens != 5 || usage.CostUSD == 0 {
		t.Errorf("explain usage = %+v", usage)
	}
	user := jsonOf(f.requests[0]["messages"])
	if !strings.Contains(user, `line 2, column 10: error: nope is not set`) || strings.Contains(user, "elsewhere") || !strings.Contains(user, `\"refund-request\"`) {
		t.Errorf("explain prompt = %s", user)
	}

	fix, err := c.Fix(ctx, sc, "")
	if err != nil || fix.Script != "on openCard\n  notify \"hi\"\nend openCard\n" || fix.Summary != "Replaced the unset variable with text." {
		t.Errorf("fix = %+v %v", fix, err)
	}
	if !strings.Contains(jsonOf(f.requests[1]["output_config"]), `"script"`) {
		t.Error("fix should use structured output")
	}
	if _, err := c.Fix(ctx, sc, "make it say goodbye"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(jsonOf(f.requests[2]["messages"]), "make it say goodbye") {
		t.Error("instruction missing from prompt")
	}
	if _, err := c.Fix(ctx, sc, ""); err == nil {
		t.Error("non-JSON fix should fail")
	}

	// Without diagnostics for this script.
	sc.Diagnostics = nil
	f2 := &fakeAPI{replies: []reply{message("end_turn", textBlock("ok"))}}
	f2.start(t).Explain(ctx, sc)
	if !strings.Contains(jsonOf(f2.requests[0]["messages"]), "found no problems") {
		t.Error("should say there are no problems")
	}
}

func TestDescribe(t *testing.T) {
	s, err := stack.Load("../../examples/refunds")
	if err != nil {
		t.Fatal(err)
	}
	d := Describe(s)
	if d.Name != "Refunds" || d.Sources["payments"] != "rest" || len(d.Backgrounds) != 2 || len(d.Cards) != 1 {
		t.Fatalf("describe = %+v", d)
	}
	rr := d.Backgrounds[0]
	if rr.ID != "refund-request" || rr.Key != "id" || !rr.HasScript || rr.Columns != 12 || rr.Fields[5].Enum[0] != "pending" {
		t.Errorf("background = %+v", rr)
	}
	if p := rr.Parts[0]; p.ID != "amount" || p.Bind != "amount" || p.Col != 1 || p.Span != 4 || p.Height != 1 {
		t.Errorf("part = %+v", p)
	}
	if c := New(Config{}); c.Model() != DefaultModel {
		t.Errorf("default model = %s", c.Model())
	}
}

// The API refuses a request whose strict tool schemas have more than
// maxStrictOptional optional properties between them.
func TestStrictToolsOptionalLimit(t *testing.T) {
	var optional func(schema map[string]any) int
	optional = func(schema map[string]any) int {
		n := 0
		required := map[string]bool{}
		if req, ok := schema["required"].([]any); ok {
			for _, r := range req {
				required[r.(string)] = true
			}
		}
		props, _ := schema["properties"].(map[string]any)
		for name, p := range props {
			if !required[name] {
				n++
			}
			if sub, ok := p.(map[string]any); ok {
				n += optional(sub)
				if items, ok := sub["items"].(map[string]any); ok {
					n += optional(items)
				}
			}
		}
		return n
	}
	total := 0
	for _, tl := range append(append([]anthropic.BetaToolUnionParam(nil), authorTools...), lookTool) {
		var decoded struct {
			Name        string         `json:"name"`
			Strict      bool           `json:"strict"`
			InputSchema map[string]any `json:"input_schema"`
		}
		b, err := json.Marshal(tl)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(b, &decoded); err != nil {
			t.Fatal(err)
		}
		if decoded.Strict {
			total += optional(decoded.InputSchema)
		}
	}
	if total > maxStrictOptional {
		t.Errorf("strict tool schemas have %d optional properties; the API allows %d", total, maxStrictOptional)
	}
}
