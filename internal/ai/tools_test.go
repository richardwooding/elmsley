package ai

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// raw is a reply with any content and usage.
func raw(stop, usage string, content ...string) reply {
	return reply{200, `{"id":"msg_x","type":"message","role":"assistant","model":"claude-opus-5-5","content":[` +
		strings.Join(content, ",") + `],"stop_reason":"` + stop + `","stop_sequence":null,"usage":` + usage + `}`}
}

// With the web on, the agent has web search and fetch; a paused turn is
// resumed; searches show as steps and are priced.
func TestWebTools(t *testing.T) {
	dir := copyExample(t)
	search := `{"type":"server_tool_use","id":"s1","name":"web_search","input":{"query":"classic shakshuka recipe"}}`
	result := `{"type":"web_search_tool_result","tool_use_id":"s1","content":[]}`
	f := &fakeAPI{replies: []reply{
		raw("pause_turn", `{"input_tokens":10,"output_tokens":5,"server_tool_use":{"web_search_requests":2,"web_fetch_requests":0}}`, search, result),
		message("end_turn", textBlock("Looked up a recipe.")),
	}}
	c := f.start(t)
	c.web = true
	var steps []string
	p, err := c.Author(ctx, dir, "Add a shakshuka recipe", Focus{}, func(s string) { steps = append(steps, s) }, nil)
	if err != nil {
		t.Fatal(err)
	}
	tools := jsonOf(f.requests[0]["tools"])
	for _, want := range []string{`"type":"web_search_20260209"`, `"type":"web_fetch_20260209"`, `"max_uses":8`} {
		if !strings.Contains(tools, want) {
			t.Errorf("tools lack %s", want)
		}
	}
	if len(f.requests) != 2 {
		t.Fatalf("%d requests; the paused turn should be resumed once", len(f.requests))
	}
	// The resumed request ends with the paused assistant turn, not a new user message.
	msgs := f.requests[1]["messages"].([]any)
	if last := msgs[len(msgs)-1].(map[string]any); last["role"] != "assistant" {
		t.Errorf("the resumed request ends with a %v message", last["role"])
	}
	if !slices.Contains(steps, `Searched the web for "classic shakshuka recipe"`) {
		t.Errorf("steps %q", steps)
	}
	if p.Usage.WebSearches != 2 || !strings.Contains(p.Usage.String(), "2 web searches") {
		t.Errorf("usage %+v: %s", p.Usage, p.Usage)
	}

	// Off, no web tools.
	off := &fakeAPI{replies: []reply{message("end_turn", textBlock("Done."))}}
	oc := off.start(t)
	if _, err := oc.Author(ctx, dir, "Nothing", Focus{}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(jsonOf(off.requests[0]["tools"]), "web_search") {
		t.Error("web tools offered with the web off")
	}
}

// A remote MCP server goes to Anthropic's connector, with its toolset and
// the beta; its use shows as a step.
func TestRemoteMCP(t *testing.T) {
	dir := copyExample(t)
	use := `{"type":"mcp_tool_use","id":"m1","name":"search_issues","server_name":"github","input":{"q":"bug"}}`
	f := &fakeAPI{replies: []reply{raw("end_turn", `{"input_tokens":10,"output_tokens":5}`, use, textBlock("Checked the issues."))}}
	c := f.start(t)
	c.mcp = []MCPServer{{Name: "github", URL: "https://example.com/mcp", Token: "secret-token"}}
	var steps []string
	if _, err := c.Author(ctx, dir, "Look at open bugs", Focus{}, func(s string) { steps = append(steps, s) }, nil); err != nil {
		t.Fatal(err)
	}
	req := jsonOf(f.requests[0])
	for _, want := range []string{
		`"mcp_servers":[{"authorization_token":"secret-token","name":"github","type":"url","url":"https://example.com/mcp"}]`,
		`{"mcp_server_name":"github","type":"mcp_toolset"}`,
	} {
		if !strings.Contains(req, want) {
			t.Errorf("request lacks %s", want)
		}
	}
	if !strings.Contains(f.headers[0].Get("anthropic-beta"), "mcp-client-2025-11-20") {
		t.Errorf("beta header = %q", f.headers[0].Get("anthropic-beta"))
	}
	if !slices.Contains(steps, "Used github: search_issues") {
		t.Errorf("steps %q", steps)
	}
}

// A local MCP server's tools are offered as server__tool and called by
// Elmsley; one that won't start is reported and skipped.
func TestLocalMCP(t *testing.T) {
	server := sdk.NewServer(&sdk.Implementation{Name: "files", Version: "1"}, nil)
	var got string
	server.AddTool(&sdk.Tool{Name: "read_file", Description: "Read a file", InputSchema: json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}},"required":["path"]}`)},
		func(_ context.Context, req *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
			var in struct{ Path string }
			json.Unmarshal(req.Params.Arguments, &in)
			got = in.Path
			return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: "eggs, tomatoes, peppers"}}}, nil
		})
	old := transportFor
	t.Cleanup(func() { transportFor = old })
	transportFor = func(m MCPServer) (sdk.Transport, error) {
		if m.Name == "broken" {
			return nil, errors.New("no such command")
		}
		ct, st := sdk.NewInMemoryTransports()
		go server.Run(context.Background(), st)
		return ct, nil
	}

	dir := copyExample(t)
	f := &fakeAPI{replies: []reply{
		message("tool_use", toolUse("t1", "files__read_file", map[string]any{"path": "/srv/recipes/shakshuka.txt"})),
		message("end_turn", textBlock("Read the recipe.")),
	}}
	c := f.start(t)
	defer c.Close()
	c.mcp = []MCPServer{{Name: "files", Command: []string{"files-server"}}, {Name: "broken", Command: []string{"nope"}}}
	var steps []string
	if _, err := c.Author(ctx, dir, "Add the recipe from my files", Focus{}, func(s string) { steps = append(steps, s) }, nil); err != nil {
		t.Fatal(err)
	}
	tools := jsonOf(f.requests[0]["tools"])
	if !strings.Contains(tools, `"name":"files__read_file"`) || !strings.Contains(tools, `"required":["path"]`) {
		t.Errorf("tools %s", tools)
	}
	if got != "/srv/recipes/shakshuka.txt" {
		t.Errorf("the server got path %q", got)
	}
	if !strings.Contains(jsonOf(f.requests[1]["messages"]), "eggs, tomatoes, peppers") {
		t.Error("the tool's result should go back to the model")
	}
	for _, want := range []string{"Used files: read_file", "The MCP server broken didn't start: no such command"} {
		if !slices.Contains(steps, want) {
			t.Errorf("steps %q lack %q", steps, want)
		}
	}
}

func TestToolName(t *testing.T) {
	if got := toolName("my-files", "read.file"); got != "my-files__read_file" {
		t.Errorf("toolName = %q", got)
	}
	if got := toolName("s", strings.Repeat("x", 100)); len(got) != 64 {
		t.Errorf("long name is %d characters", len(got))
	}
}
