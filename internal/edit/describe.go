package edit

import (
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
	}
	return "Edit: " + op.Op
}
