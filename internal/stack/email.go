package stack

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// Email is a message template, emails/<name>.yaml. Scripts send it with
// email.send(to: …, template: "<name>", data: record): each {{field}} in the
// subject and body is replaced by that field of data ({{a.b}} reaches into a
// record inside it).
type Email struct {
	Name string `yaml:"-"` // the file name without .yaml

	// Background, if set, is the background whose records fill the
	// template, so its placeholders can be checked against its fields.
	Background string `yaml:"background,omitempty"`
	Subject    string `yaml:"subject"`
	Body       string `yaml:"body"`
}

// Email returns the email template with the given name, or nil.
func (s *Stack) Email(name string) *Email {
	for _, e := range s.Emails {
		if e.Name == name {
			return e
		}
	}
	return nil
}

var placeholderPath = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)*$`)

// Fill replaces each {{path}} in text with what value returns for it, the
// path split at dots. Spaces inside the braces are ignored. It is an error
// for {{ to have no closing }} or to hold anything but a dotted name. With
// a nil value, Fill only checks text and lists its placeholders.
func Fill(text string, value func(path []string) (string, error)) (string, []string, error) {
	var out strings.Builder
	var names []string
	for {
		i := strings.Index(text, "{{")
		if i < 0 {
			out.WriteString(text)
			return out.String(), names, nil
		}
		out.WriteString(text[:i])
		rest := text[i+2:]
		j := strings.Index(rest, "}}")
		if j < 0 {
			return "", nil, errors.New("a {{ has no closing }}")
		}
		name := strings.TrimSpace(rest[:j])
		if !placeholderPath.MatchString(name) {
			return "", nil, fmt.Errorf("{{%s}} is not a field name; placeholders look like {{name}} or {{customer.email}}", rest[:j])
		}
		names = append(names, name)
		if value != nil {
			v, err := value(strings.Split(name, "."))
			if err != nil {
				return "", nil, err
			}
			out.WriteString(v)
		}
		text = rest[j+2:]
	}
}
