package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/anthropics/anthropic-sdk-go/v2"

	"github.com/richardwooding/elmsley/internal/edit"
	"github.com/richardwooding/elmsley/internal/stack"
)

const copilotSystem = `You help people write Patter scripts in Elmsley, a HyperCard-like builder for internal tools.
You are given one script, where it lives, the problems the checker found in it, and a description of the
stack (its cards, backgrounds, fields and parts), which tells you which names the script can use.

` + "# Patter reference\n\n"

// ScriptContext is the script the copilot works on and its surroundings.
type ScriptContext struct {
	Path        string            // e.g. cards/dashboard/card.pat
	Source      string            // the script as currently written, saved or not
	Diagnostics []edit.Diagnostic // checker findings for this script
	Stack       *stack.Stack
}

func (sc ScriptContext) prompt(task string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n\nScript %s:\n```patter\n%s\n```\n", task, sc.Path, sc.Source)
	var mine []edit.Diagnostic
	for _, d := range sc.Diagnostics {
		if d.File == sc.Path {
			mine = append(mine, d)
		}
	}
	if len(mine) == 0 {
		b.WriteString("\nThe checker found no problems in this script.\n")
	} else {
		b.WriteString("\nThe checker found:\n")
		for _, d := range mine {
			fmt.Fprintf(&b, "- line %d, column %d: %s: %s\n", d.Line, d.Col, d.Severity, d.Message)
		}
	}
	if sc.Stack != nil {
		desc, _ := json.Marshal(Describe(sc.Stack))
		fmt.Fprintf(&b, "\nThe stack:\n%s\n", desc)
	}
	return b.String()
}

func copilotParams(user string) anthropic.BetaMessageNewParams {
	return anthropic.BetaMessageNewParams{
		MaxTokens: 16000,
		System: []anthropic.BetaTextBlockParam{{
			Text:         copilotSystem + patterReference,
			CacheControl: anthropic.NewBetaCacheControlEphemeralParam(),
		}},
		Messages: []anthropic.BetaMessageParam{anthropic.NewBetaUserMessage(anthropic.NewBetaTextBlock(user))},
	}
}

// Explain describes what a script does, and what its problems mean.
func (c *Client) Explain(ctx context.Context, sc ScriptContext) (string, Usage, error) {
	p := copilotParams(sc.prompt("Explain what this script does, in a few short plain sentences for the person who maintains it. " +
		"Mention which messages it handles and what each does. If the checker found problems, explain each one and how to fix it."))
	p.OutputConfig = anthropic.BetaOutputConfigParam{Effort: anthropic.BetaOutputConfigEffortLow}
	var usage Usage
	defer c.report("explain", &usage)
	msg, err := c.send(ctx, p, &usage)
	if err != nil {
		return "", usage, err
	}
	return strings.TrimSpace(text(msg)), usage, nil
}

// Fix is a proposed new version of a script.
type Fix struct {
	Script  string `json:"script"`
	Summary string `json:"summary"`
	Usage   Usage  `json:"usage"`
}

// Fix rewrites a script to fix its problems, or to do what instruction asks.
// The result is a proposal: the person reviews it in the editor and saves it.
func (c *Client) Fix(ctx context.Context, sc ScriptContext, instruction string) (*Fix, error) {
	task := "Fix the problems the checker found in this script, changing as little as possible."
	if strings.TrimSpace(instruction) != "" {
		task = "Change this script as follows, and fix any problems the checker found: " + instruction
	}
	p := copilotParams(sc.prompt(task + " Return the complete new script, and a one-sentence summary of what you changed."))
	p.OutputConfig = anthropic.BetaOutputConfigParam{
		Effort: anthropic.BetaOutputConfigEffortMedium,
		Format: anthropic.BetaJSONOutputFormatParam{Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"script":  map[string]any{"type": "string", "description": "the complete new script"},
				"summary": map[string]any{"type": "string", "description": "one sentence: what changed"},
			},
			"required":             []string{"script", "summary"},
			"additionalProperties": false,
		}},
	}
	var usage Usage
	defer c.report("fix", &usage)
	msg, err := c.send(ctx, p, &usage)
	if err != nil {
		return nil, err
	}
	fix := Fix{Usage: usage}
	if err := json.Unmarshal([]byte(text(msg)), &fix); err != nil {
		return nil, fmt.Errorf("the AI's answer was not valid JSON: %w", err)
	}
	if !strings.HasSuffix(fix.Script, "\n") {
		fix.Script += "\n"
	}
	return &fix, nil
}
