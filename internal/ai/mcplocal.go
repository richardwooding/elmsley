package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// MCPServer is an MCP server the authoring agent may use: remote (URL,
// reached by Anthropic's MCP connector, with an optional bearer Token) or
// local (Command, which Elmsley runs and connects to itself).
type MCPServer struct {
	Name    string
	URL     string
	Token   string
	Command []string
	Env     map[string]string
}

// localCallTimeout bounds one call to a local MCP server's tool.
const localCallTimeout = 60 * time.Second

// localMCP holds the local MCP servers, started on first use and kept until
// the client is closed.
type localMCP struct {
	mu      sync.Mutex
	started bool
	tools   map[string]localTool // by the name the agent knows it by
	params  []anthropic.BetaToolUnionParam
	notes   []string // servers that didn't start, said once to each agent run
	closers []func()
}

type localTool struct {
	server, tool string
	session      *sdk.ClientSession
}

// transportFor makes the transport to a local server; tests replace it.
var transportFor = func(m MCPServer) (sdk.Transport, error) {
	cmd := exec.Command(m.Command[0], m.Command[1:]...)
	cmd.Env = os.Environ()
	for k, v := range m.Env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	return &sdk.CommandTransport{Command: cmd}, nil
}

// toolName is a server's tool as the agent sees it: server__tool, in the
// characters and length the API allows.
var badToolChars = regexp.MustCompile(`[^A-Za-z0-9_-]`)

func toolName(server, tool string) string {
	n := badToolChars.ReplaceAllString(server+"__"+tool, "_")
	if len(n) > 64 {
		n = n[:64]
	}
	return n
}

// start connects to every local server, once, and lists their tools.
func (l *localMCP) start(ctx context.Context, servers []MCPServer) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.started {
		return
	}
	l.started = true
	l.tools = map[string]localTool{}
	client := sdk.NewClient(&sdk.Implementation{Name: "elmsley", Version: "1"}, nil)
	for _, m := range servers {
		if len(m.Command) == 0 {
			continue
		}
		fail := func(err error) {
			l.notes = append(l.notes, fmt.Sprintf("The MCP server %s didn't start: %v", m.Name, err))
		}
		t, err := transportFor(m)
		if err != nil {
			fail(err)
			continue
		}
		cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		session, err := client.Connect(cctx, t, nil)
		if err != nil {
			cancel()
			fail(err)
			continue
		}
		list, err := session.ListTools(cctx, &sdk.ListToolsParams{})
		cancel()
		if err != nil {
			session.Close()
			fail(err)
			continue
		}
		l.closers = append(l.closers, func() { session.Close() })
		for _, tool := range list.Tools {
			name := toolName(m.Name, tool.Name)
			if _, dup := l.tools[name]; dup {
				continue
			}
			l.tools[name] = localTool{server: m.Name, tool: tool.Name, session: session}
			desc := tool.Description
			if desc == "" {
				desc = tool.Name
			}
			l.params = append(l.params, anthropic.BetaToolUnionParam{OfTool: &anthropic.BetaToolParam{
				Name:                name,
				Description:         anthropic.String(fmt.Sprintf("%s (from the MCP server %s)", desc, m.Name)),
				EagerInputStreaming: anthropic.Bool(true),
				InputSchema:         inputSchema(tool.InputSchema),
			}})
		}
	}
}

// inputSchema passes an MCP tool's JSON schema through to the API.
func inputSchema(schema any) anthropic.BetaToolInputSchemaParam {
	var m map[string]any
	if data, err := json.Marshal(schema); err == nil {
		json.Unmarshal(data, &m)
	}
	out := anthropic.BetaToolInputSchemaParam{Properties: m["properties"]}
	if req, ok := m["required"].([]any); ok {
		for _, r := range req {
			if s, ok := r.(string); ok {
				out.Required = append(out.Required, s)
			}
		}
	}
	for k, v := range m {
		if k == "type" || k == "properties" || k == "required" {
			continue
		}
		if out.ExtraFields == nil {
			out.ExtraFields = map[string]any{}
		}
		out.ExtraFields[k] = v
	}
	if out.Properties == nil {
		out.Properties = map[string]any{}
	}
	return out
}

// call runs a local tool by the agent's name for it. ok is false for a
// name that isn't one.
func (l *localMCP) call(ctx context.Context, name string, input []byte, step func(string)) (out string, isErr, ok bool) {
	l.mu.Lock()
	t, ok := l.tools[name]
	l.mu.Unlock()
	if !ok {
		return "", false, false
	}
	step("Used " + t.server + ": " + t.tool)
	ctx, cancel := context.WithTimeout(ctx, localCallTimeout)
	defer cancel()
	res, err := t.session.CallTool(ctx, &sdk.CallToolParams{Name: t.tool, Arguments: json.RawMessage(input)})
	if err != nil {
		return fmt.Sprintf("the MCP server %s failed: %v", t.server, err), true, true
	}
	var parts []string
	for _, c := range res.Content {
		switch c := c.(type) {
		case *sdk.TextContent:
			parts = append(parts, c.Text)
		default:
			parts = append(parts, fmt.Sprintf("[%T content not shown]", c))
		}
	}
	text := strings.Join(parts, "\n")
	if text == "" {
		text = "(no content)"
	}
	return text, res.IsError, true
}

func (l *localMCP) close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, c := range l.closers {
		c()
	}
	l.closers, l.tools, l.params, l.started = nil, nil, nil, false
}
