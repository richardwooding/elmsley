package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"

	"github.com/richardwooding/elmsley/internal/patter/ast"
	"github.com/richardwooding/elmsley/internal/patter/interp"
)

const askSystem = `You answer questions asked by scripts inside an internal business tool.
Answer the question directly and concisely, using the context given. Do not add commentary.
If the context does not contain enough information, give your best answer from what is there.`

// Ask answers `ask ai prompt with context as type`. The answer is
// constrained by structured outputs to the JSON form of the type; the
// interpreter checks it against the type again afterwards.
func (c *Client) Ask(ctx context.Context, prompt string, data interp.Value, as ast.Type) (interp.Value, error) {
	schema, viaText := TypeSchema(as)
	user := prompt
	if _, none := data.(interp.Empty); !none && data != nil {
		js, err := json.Marshal(interp.JSONValue(data))
		if err != nil {
			return nil, err
		}
		user += "\n\nContext (JSON):\n" + string(js)
	}
	var usage Usage
	defer c.report("ask ai", &usage)
	msg, err := c.send(ctx, anthropic.BetaMessageNewParams{
		MaxTokens: 16000,
		System:    []anthropic.BetaTextBlockParam{{Text: askSystem}},
		Messages:  []anthropic.BetaMessageParam{anthropic.NewBetaUserMessage(anthropic.NewBetaTextBlock(user))},
		OutputConfig: anthropic.BetaOutputConfigParam{
			Effort: anthropic.BetaOutputConfigEffortLow, // scripts wait on the answer
			Format: anthropic.BetaJSONOutputFormatParam{Schema: wrap(schema)},
		},
	}, &usage)
	if err != nil {
		return nil, err
	}
	var out struct {
		Answer any `json:"answer"`
	}
	if err := json.Unmarshal([]byte(text(msg)), &out); err != nil {
		return nil, fmt.Errorf("the AI's answer was not valid JSON: %w", err)
	}
	if viaText {
		s, ok := out.Answer.(string)
		if !ok {
			return nil, fmt.Errorf("the AI's answer was not JSON text")
		}
		var v any
		if err := json.Unmarshal([]byte(s), &v); err != nil {
			return nil, fmt.Errorf("the AI's answer was not valid JSON: %w", err)
		}
		out.Answer = v
	}
	return fromAnswer(out.Answer, as), nil
}

func parseDate(s string) (interp.Date, bool) {
	if t, err := time.Parse(time.DateOnly, s); err == nil {
		return interp.Date{T: t, DateOnly: true}, true
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return interp.Date{T: t}, true
	}
	return interp.Date{}, false
}

// wrap puts a schema under an "answer" property: structured outputs need an
// object at the top level.
func wrap(schema map[string]any) map[string]any {
	return map[string]any{
		"type":                 "object",
		"properties":           map[string]any{"answer": schema},
		"required":             []string{"answer"},
		"additionalProperties": false,
	}
}

// TypeSchema converts a Patter type to the JSON schema structured outputs
// use. Structured outputs need closed objects, so a type that allows any
// record (`record`, `any`) is asked for as JSON text instead, and viaText is
// true: the caller parses the text.
func TypeSchema(t ast.Type) (schema map[string]any, viaText bool) {
	if open(t) {
		return map[string]any{"type": "string", "description": "a JSON value"}, true
	}
	return schemaOf(t), false
}

// open reports whether a type allows records of unknown shape.
func open(t ast.Type) bool {
	switch t := t.(type) {
	case *ast.NamedType:
		return t.Name == "record" || t.Name == "any"
	case *ast.ListType:
		return open(t.Elem)
	case *ast.ShapeType:
		for _, f := range t.Fields {
			if open(f.Type) {
				return true
			}
		}
	}
	return false
}

func schemaOf(t ast.Type) map[string]any {
	switch t := t.(type) {
	case nil:
		return map[string]any{"type": "string"}
	case *ast.NamedType:
		switch t.Name {
		case "number":
			return map[string]any{"type": "number"}
		case "boolean":
			return map[string]any{"type": "boolean"}
		case "date":
			return map[string]any{"type": "string", "description": "a date as YYYY-MM-DD"}
		}
		return map[string]any{"type": "string"}
	case *ast.ListType:
		return map[string]any{"type": "array", "items": schemaOf(t.Elem)}
	case *ast.OneOfType:
		var options []any
		for _, e := range t.Options.Elems {
			options = append(options, literal(e))
		}
		return map[string]any{"enum": options}
	case *ast.ShapeType:
		props := map[string]any{}
		var required []string
		for _, f := range t.Fields {
			props[f.Name] = schemaOf(f.Type)
			required = append(required, f.Name)
		}
		return map[string]any{"type": "object", "properties": props, "required": required, "additionalProperties": false}
	}
	return map[string]any{"type": "string"}
}

// literal is the JSON value of a `one of` option.
func literal(e ast.Expr) any {
	switch e := e.(type) {
	case *ast.StringLit:
		return e.Value
	case *ast.NumberLit:
		return e.Value
	case *ast.UnaryExpr:
		if n, ok := e.X.(*ast.NumberLit); ok {
			return -n.Value
		}
	}
	return nil
}

// fromAnswer converts the decoded answer to a Patter value, turning dates
// (sent as text) back into dates where the type expects them.
func fromAnswer(v any, t ast.Type) interp.Value {
	switch t := t.(type) {
	case *ast.NamedType:
		if t.Name == "date" {
			if s, ok := v.(string); ok {
				if d, ok := parseDate(s); ok {
					return d
				}
			}
		}
	case *ast.ListType:
		if items, ok := v.([]any); ok {
			l := &interp.List{Elems: make([]interp.Value, len(items))}
			for i, item := range items {
				l.Elems[i] = fromAnswer(item, t.Elem)
			}
			return l
		}
	case *ast.ShapeType:
		if obj, ok := v.(map[string]any); ok {
			r := interp.NewRecord()
			for _, f := range t.Fields {
				r.Set(f.Name, fromAnswer(obj[f.Name], f.Type))
			}
			return r
		}
	}
	return interp.FromJSON(v)
}
