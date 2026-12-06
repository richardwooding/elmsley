// Package ai connects Elmsley to Claude: the authoring agent that turns a
// request into proposed stack edits, the script copilot, and `ask ai` in
// running scripts.
//
// Requests go through the Messages API (beta namespace, for server-side
// refusal fallbacks). Credentials follow the SDK's usual lookup
// (ANTHROPIC_API_KEY, ANTHROPIC_AUTH_TOKEN, a profile from `ant auth login`)
// unless the workspace sets a key.
package ai

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"github.com/richardwooding/elmsley/internal/stack"
)

// DefaultModel is used when the workspace names none.
const DefaultModel = "claude-opus-5-5"

//go:embed prompt/patter.md
var patterReference string

// Config says how to reach the model.
type Config struct {
	Model   string // default DefaultModel
	APIKey  string // optional; otherwise the SDK's usual credential lookup
	BaseURL string // optional; for tests
	// OnUsage, if set, is called after each feature call (feature is
	// "author", "explain", "fix" or "ask ai") with what it used, even if
	// it failed. It may be called concurrently.
	OnUsage func(feature string, u Usage)
	// Renderer, if set and available, lets the authoring agent look at the
	// cards it lays out (see package render).
	Renderer Renderer
	// Web lets the authoring agent search and read the web.
	Web bool
	// MCPServers are MCP servers the authoring agent may use.
	MCPServers []MCPServer
}

// Renderer draws a card of a stack as people see it.
type Renderer interface {
	// Available reports whether cards can be drawn here.
	Available(ctx context.Context) bool
	// Card draws the card or bound background (its first record) with the
	// given ID, at desktop width or a phone's, returning the image and its
	// media type.
	Card(ctx context.Context, s *stack.Stack, id string, phone bool) ([]byte, string, error)
}

// Client calls Claude for Elmsley's AI features. It is safe for concurrent use.
type Client struct {
	api      anthropic.Client
	model    string
	onUsage  func(string, Usage)
	renderer Renderer
	web      bool
	mcp      []MCPServer
	local    localMCP
}

// New returns a client.
func New(cfg Config) *Client {
	var opts []option.RequestOption
	if cfg.APIKey != "" {
		opts = append(opts, option.WithAPIKey(cfg.APIKey))
	}
	if cfg.BaseURL != "" {
		opts = append(opts, option.WithBaseURL(cfg.BaseURL))
	}
	model := cfg.Model
	if model == "" {
		model = DefaultModel
	}
	return &Client{api: anthropic.NewClient(opts...), model: model, onUsage: cfg.OnUsage, renderer: cfg.Renderer, web: cfg.Web, mcp: cfg.MCPServers}
}

// Close stops the local MCP servers the client started.
func (c *Client) Close() { c.local.close() }

// tools returns the authoring agent's tools for one run (and the remote MCP
// servers, which travel separately): its own, plus looking at cards, the
// web and MCP servers when it has them.
func (c *Client) tools(ctx context.Context, step func(string)) ([]anthropic.BetaToolUnionParam, []anthropic.BetaRequestMCPServerURLDefinitionParam, bool) {
	tools := append([]anthropic.BetaToolUnionParam(nil), authorTools...)
	look := c.renderer != nil && c.renderer.Available(ctx)
	if look {
		tools = append(tools, lookTool)
	}
	if c.web {
		tools = append(tools,
			anthropic.BetaToolUnionParam{OfWebSearchTool20260209: &anthropic.BetaWebSearchTool20260209Param{MaxUses: anthropic.Int(8)}},
			anthropic.BetaToolUnionParam{OfWebFetchTool20260209: &anthropic.BetaWebFetchTool20260209Param{MaxUses: anthropic.Int(8)}},
		)
	}
	var remote []anthropic.BetaRequestMCPServerURLDefinitionParam
	for _, m := range c.mcp {
		if m.URL == "" {
			continue
		}
		r := anthropic.BetaRequestMCPServerURLDefinitionParam{Name: m.Name, URL: m.URL}
		if m.Token != "" {
			r.AuthorizationToken = anthropic.String(m.Token)
		}
		remote = append(remote, r)
		tools = append(tools, anthropic.BetaToolUnionParam{OfMCPToolset: &anthropic.BetaMCPToolsetParam{MCPServerName: m.Name}})
	}
	if len(c.mcp) > len(remote) {
		c.local.start(ctx, c.mcp)
		c.local.mu.Lock()
		tools = append(tools, c.local.params...)
		notes := c.local.notes
		c.local.mu.Unlock()
		for _, n := range notes {
			step(n)
		}
	}
	return tools, remote, look
}

// Model returns the model the client uses.
func (c *Client) Model() string { return c.model }

// send makes one request, adding what it used to u. It fills in the model
// and asks for server-side refusal fallbacks, so a request a safety
// classifier declines is re-served by a fallback model instead of failing.
func (c *Client) send(ctx context.Context, p anthropic.BetaMessageNewParams, u *Usage) (*anthropic.BetaMessage, error) {
	msg, err := c.api.Beta.Messages.New(ctx, c.prepare(p))
	if err != nil {
		return nil, explain(err)
	}
	return finish(msg, u)
}

// stream is send for a long request: the response streams, so it is not
// limited by the SDK's timeout for non-streaming requests, and onText (if
// set) receives the response's text as it is written.
func (c *Client) stream(ctx context.Context, p anthropic.BetaMessageNewParams, u *Usage, onText func(string)) (*anthropic.BetaMessage, error) {
	s := c.api.Beta.Messages.NewStreaming(ctx, c.prepare(p))
	defer s.Close()
	var msg anthropic.BetaMessage
	for s.Next() {
		ev := s.Current()
		if err := msg.Accumulate(ev); err != nil {
			return nil, fmt.Errorf("reading the AI's answer: %w", err)
		}
		if d, ok := ev.AsAny().(anthropic.BetaRawContentBlockDeltaEvent); ok && onText != nil {
			if t, ok := d.Delta.AsAny().(anthropic.BetaTextDelta); ok {
				onText(t.Text)
			}
		}
	}
	if err := s.Err(); err != nil {
		return nil, explain(err)
	}
	return finish(&msg, u)
}

// prepare fills in the model and asks for server-side refusal fallbacks.
func (c *Client) prepare(p anthropic.BetaMessageNewParams) anthropic.BetaMessageNewParams {
	p.Model = anthropic.Model(c.model)
	p.Betas = append(p.Betas, anthropic.AnthropicBetaServerSideFallback2026_07_01)
	p.Fallbacks = anthropic.BetaFallbacksParamOfDefault()
	return p
}

// finish counts a response's usage and turns a refusal or a cut-off answer
// into an error.
func finish(msg *anthropic.BetaMessage, u *Usage) (*anthropic.BetaMessage, error) {
	u.add(string(msg.Model), msg.Usage) // billed even if refused or cut off
	switch msg.StopReason {
	case anthropic.BetaStopReasonRefusal:
		return nil, errors.New("the AI declined this request")
	case anthropic.BetaStopReasonMaxTokens:
		return nil, errors.New("the AI's answer was too long and was cut off")
	}
	return msg, nil
}

// report passes a feature call's usage to the OnUsage hook.
func (c *Client) report(feature string, u *Usage) {
	if c.onUsage != nil && u.Requests > 0 {
		c.onUsage(feature, *u)
	}
}

// explain turns API errors into messages fit for the UI.
func explain(err error) error {
	var apierr *anthropic.Error
	if errors.As(err, &apierr) {
		switch apierr.StatusCode {
		case 401, 403:
			return errors.New("the Anthropic API key is missing or not allowed; set ANTHROPIC_API_KEY or ai.api_key in elmsley.yaml")
		case 404:
			return fmt.Errorf("the AI model was not found: %w", err)
		case 429:
			return errors.New("the AI is rate limited; try again in a moment")
		case 529:
			return errors.New("the AI service is overloaded; try again in a moment")
		}
		if apierr.StatusCode >= 500 {
			return errors.New("the AI service had a problem; try again in a moment")
		}
		return fmt.Errorf("AI request failed: %w", err)
	}
	if errors.Is(err, context.Canceled) {
		return err
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		return fmt.Errorf("could not reach the AI service: %w", ue.Err)
	}
	if strings.Contains(err.Error(), "no API key") || strings.Contains(err.Error(), "authentication") {
		return errors.New("no Anthropic credentials found; set ANTHROPIC_API_KEY or ai.api_key in elmsley.yaml")
	}
	return err
}

// text joins the text blocks of a response.
func text(msg *anthropic.BetaMessage) string {
	var b strings.Builder
	for _, block := range msg.Content {
		if t, ok := block.AsAny().(anthropic.BetaTextBlock); ok {
			b.WriteString(t.Text)
		}
	}
	return b.String()
}
