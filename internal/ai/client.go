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
}

// Client calls Claude for Elmsley's AI features. It is safe for concurrent use.
type Client struct {
	api   anthropic.Client
	model string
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
	return &Client{api: anthropic.NewClient(opts...), model: model}
}

// Model returns the model the client uses.
func (c *Client) Model() string { return c.model }

// send makes one request. It fills in the model and asks for server-side
// refusal fallbacks, so a request a safety classifier declines is re-served
// by a fallback model instead of failing.
func (c *Client) send(ctx context.Context, p anthropic.BetaMessageNewParams) (*anthropic.BetaMessage, error) {
	p.Model = anthropic.Model(c.model)
	p.Betas = append(p.Betas, anthropic.AnthropicBetaServerSideFallback2026_07_01)
	p.Fallbacks = anthropic.BetaFallbacksParamOfDefault()
	msg, err := c.api.Beta.Messages.New(ctx, p)
	if err != nil {
		return nil, explain(err)
	}
	switch msg.StopReason {
	case anthropic.BetaStopReasonRefusal:
		return nil, errors.New("the AI declined this request")
	case anthropic.BetaStopReasonMaxTokens:
		return nil, errors.New("the AI's answer was too long and was cut off")
	}
	return msg, nil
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
