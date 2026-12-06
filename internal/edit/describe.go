package edit

import (
	"cmp"
	"fmt"
	"strings"
)

func ownerName(op Op) string {
	switch {
	case op.Card != "":
		return "card " + op.Card
	case op.Background != "":
		return "background " + op.Background
	}
	return "the stack"
}

// ScriptName names the script an op is about, such as "the script of card dashboard".
func ScriptName(op Op) string {
	if op.Part != "" {
		return fmt.Sprintf("the script of part %s on %s", op.Part, ownerName(op))
	}
	return "the script of " + ownerName(op)
}

// Describe says what an edit does, for the person reviewing it.
func Describe(op Op) string {
	switch op.Op {
	case "addPart":
		kind, label := "part", ""
		if op.Set != nil && op.Set.Kind != nil {
			kind = *op.Set.Kind
		}
		if op.Set != nil && op.Set.Label != nil && *op.Set.Label != "" {
			label = fmt.Sprintf(" %q", *op.Set.Label)
		}
		return fmt.Sprintf("Add %s%s to %s", kind, label, ownerName(op))
	case "updatePart":
		var what []string
		if s := op.Set; s != nil {
			if s.Label != nil {
				what = append(what, fmt.Sprintf("label to %q", *s.Label))
			}
			if s.Kind != nil {
				what = append(what, "kind to "+*s.Kind)
			}
			if s.Bind != nil {
				what = append(what, fmt.Sprintf("field to %q", *s.Bind))
			}
			if s.Row != nil || s.Col != nil || s.Span != nil || s.Height != nil {
				what = append(what, "position or size")
			}
			if s.Visible != nil {
				what = append(what, fmt.Sprintf("visible to %v", *s.Visible))
			}
			if s.Enabled != nil {
				what = append(what, fmt.Sprintf("enabled to %v", *s.Enabled))
			}
			if s.Props != nil {
				what = append(what, "settings")
			}
		}
		if len(what) == 0 {
			return fmt.Sprintf("Update part %s on %s", op.Part, ownerName(op))
		}
		return fmt.Sprintf("Change part %s on %s: %s", op.Part, ownerName(op), strings.Join(what, ", "))
	case "deletePart":
		return fmt.Sprintf("Delete part %s from %s", op.Part, ownerName(op))
	case "setScript":
		if op.Script != nil && strings.TrimSpace(*op.Script) == "" {
			return "Remove " + ScriptName(op)
		}
		return "Write " + ScriptName(op)
	case "addCard":
		return fmt.Sprintf("Add card %q", op.Name)
	case "renameCard":
		return fmt.Sprintf("Rename card %s to %q", op.Card, op.Name)
	case "deleteCard":
		return "Delete card " + op.Card
	case "addBackground":
		name := op.Background
		if c := op.BackgroundSet; c != nil && c.Name != nil {
			name = *c.Name
		}
		desc := fmt.Sprintf("Add background %s", name)
		var about []string
		if c := op.BackgroundSet; c != nil && c.Source != nil && *c.Source != "" {
			about = append(about, "source "+*c.Source)
			if c.Table != nil && *c.Table != "" {
				about = append(about, "table "+*c.Table)
			}
		}
		about = append(about, fmt.Sprintf("%d %s", len(op.Fields), plural(len(op.Fields), "field", "fields")))
		return desc + " (" + strings.Join(about, ", ") + ")"
	case "deleteBackground":
		return "Delete background " + op.Background
	case "setSeed":
		if len(op.Records) == 0 {
			return "Remove the sample records of background " + op.Background
		}
		return fmt.Sprintf("Set %d sample %s for background %s", len(op.Records), plural(len(op.Records), "record", "records"), op.Background)
	case "addField":
		name, typ := "", ""
		if c := op.FieldSet; c != nil && c.Name != nil && c.Type != nil {
			name, typ = *c.Name, *c.Type
		}
		return fmt.Sprintf("Add %s field %s to background %s", typ, name, op.Background)
	case "updateField":
		var what []string
		if c := op.FieldSet; c != nil {
			if c.Name != nil && *c.Name != op.Field {
				what = append(what, "rename to "+*c.Name)
			}
			if c.Type != nil {
				what = append(what, "type to "+*c.Type)
			}
			if c.Label != nil {
				what = append(what, fmt.Sprintf("label to %q", *c.Label))
			}
			if c.Enum != nil {
				what = append(what, "choices")
			}
			if c.Required != nil {
				what = append(what, fmt.Sprintf("required to %v", *c.Required))
			}
			if c.Multiline != nil {
				what = append(what, fmt.Sprintf("multiline to %v", *c.Multiline))
			}
		}
		return strings.TrimSuffix(fmt.Sprintf("Change field %s of background %s: %s", op.Field, op.Background, strings.Join(what, ", ")), ": ")
	case "deleteField":
		return fmt.Sprintf("Delete field %s from background %s", op.Field, op.Background)
	case "updateBackground":
		var what []string
		if c := op.BackgroundSet; c != nil {
			for _, kv := range []struct {
				name string
				v    *string
			}{{"name", c.Name}, {"source", c.Source}, {"table", c.Table}, {"path", c.Path}, {"key", c.Key}} {
				if kv.v != nil {
					what = append(what, fmt.Sprintf("%s to %q", kv.name, *kv.v))
				}
			}
		}
		return strings.TrimSuffix(fmt.Sprintf("Change background %s: %s", op.Background, strings.Join(what, ", ")), ": ")
	case "setTheme":
		var what []string
		if c := op.ThemeSet; c != nil {
			if c.Accent != nil {
				what = append(what, "accent to "+cmp.Or(*c.Accent, "Elmsley's"))
			}
			if c.Mode != nil {
				what = append(what, "theme to "+cmp.Or(*c.Mode, "system"))
			}
		}
		return strings.TrimSuffix("Look: "+strings.Join(what, ", "), ": ")
	case "addAsset":
		return fmt.Sprintf("Add file %s", op.Name)
	case "deleteAsset":
		return fmt.Sprintf("Delete file %s", op.Name)
	case "setEmail":
		return fmt.Sprintf("Write email template %s", op.Name)
	case "deleteEmail":
		return fmt.Sprintf("Delete email template %s", op.Name)
	case "setMCP":
		var what []string
		if c := op.MCPSet; c != nil {
			if c.Records != nil {
				what = append(what, "records to "+cmp.Or(*c.Records, "none"))
			}
			if c.Actions != nil {
				what = append(what, "actions to ["+strings.Join(*c.Actions, ", ")+"]")
			}
		}
		return strings.TrimSuffix("Agents (MCP): "+strings.Join(what, ", "), ": ")
	case "setAction":
		if op.Agents != nil && *op.Agents {
			return fmt.Sprintf("Let agents press button %s on %s", op.Part, ownerName(op))
		}
		return fmt.Sprintf("Stop agents pressing button %s on %s", op.Part, ownerName(op))
	case "setSource":
		if op.Kind == "" {
			return "Remove source " + op.Name
		}
		return fmt.Sprintf("Set source %s to %s", op.Name, op.Kind)
	}
	return "Edit: " + op.Op
}

// plural is one or many, as n says.
func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
