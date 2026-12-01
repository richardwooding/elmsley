package stdlib

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"slices"
	"sort"
	"strings"

	"github.com/richardwooding/elmsley/internal/patter/interp"
	"github.com/richardwooding/elmsley/internal/stack"
)

// Message is one email from a script. Addresses have been checked; the
// sender is not a script's to choose, so the Mailer supplies it.
type Message struct {
	To      []string
	Cc      []string
	ReplyTo string // "" if not given
	Subject string // a single line
	Body    string // plain text
}

// Mailer delivers the messages scripts send.
type Mailer interface {
	Send(ctx context.Context, m Message) error
}

// Templates finds a stack's email template by name, or returns nil.
type Templates func(name string) *stack.Email

// emailArgs are email.send's named arguments.
var emailArgs = []string{"to", "subject", "body", "template", "data", "cc", "replyTo"}

func emailFuncs(m Mailer, t Templates) map[string]builtinFn {
	return map[string]builtinFn{
		// send(to:, subject:, body:, cc:, replyTo:) sends a plain-text email.
		// to and cc take an address or a list of them. Instead of subject
		// and body, template: names one of the stack's email templates,
		// filled from the record given as data:.
		"send": func(ctx context.Context, pos []interp.Value, named map[string]interp.Value) (interp.Value, error) {
			msg, err := emailMessage(pos, named, t)
			if err != nil {
				return nil, err
			}
			if m == nil {
				return nil, errors.New("email is not set up here; add an email section to elmsley.yaml")
			}
			return nil, m.Send(ctx, msg)
		},
	}
}

func emailMessage(pos []interp.Value, named map[string]interp.Value, t Templates) (Message, error) {
	if len(pos) > 0 {
		return Message{}, errors.New("takes named arguments: to:, and subject: and body: or template: and data:, and optionally cc: and replyTo:")
	}
	var unknown, missing []string
	for name := range named {
		if !slices.Contains(emailArgs, name) {
			unknown = append(unknown, name)
		}
	}
	sort.Strings(unknown)
	if len(unknown) > 0 {
		return Message{}, fmt.Errorf("has no argument named %q", unknown[0])
	}
	_, templated := named["template"]
	required := []string{"to", "subject", "body"}
	if templated {
		required = []string{"to"}
		for _, name := range []string{"subject", "body"} {
			if _, ok := named[name]; ok {
				return Message{}, fmt.Errorf("takes template: or %s:, not both; the template has its own", name)
			}
		}
	} else if _, ok := named["data"]; ok {
		return Message{}, errors.New("data: fills a template; give template: too")
	}
	for _, name := range required {
		if _, ok := named[name]; !ok {
			missing = append(missing, name+":")
		}
	}
	if len(missing) > 0 {
		return Message{}, fmt.Errorf("needs %s", strings.Join(missing, ", "))
	}

	var msg Message
	var err error
	if msg.To, err = addresses(named["to"], "to"); err != nil {
		return Message{}, err
	}
	if len(msg.To) == 0 {
		return Message{}, errors.New("to: needs at least one address")
	}
	if v, ok := named["cc"]; ok {
		if msg.Cc, err = addresses(v, "cc"); err != nil {
			return Message{}, err
		}
	}
	if v, ok := named["replyTo"]; ok {
		s, err := textArg(v, "replyTo:")
		if err != nil {
			return Message{}, err
		}
		if s != "" {
			if msg.ReplyTo, err = address(s, "replyTo"); err != nil {
				return Message{}, err
			}
		}
	}
	if templated {
		if msg.Subject, msg.Body, err = fillTemplate(named["template"], named["data"], t); err != nil {
			return Message{}, err
		}
	} else {
		if msg.Subject, err = textArg(named["subject"], "subject:"); err != nil {
			return Message{}, err
		}
		if msg.Body, err = textArg(named["body"], "body:"); err != nil {
			return Message{}, err
		}
	}
	// A line break would start a new header.
	msg.Subject = strings.Join(strings.Fields(msg.Subject), " ")
	return msg, nil
}

// fillTemplate fills the named template's subject and body from data, a
// record (or empty, for a template without placeholders).
func fillTemplate(nameArg, dataArg interp.Value, t Templates) (subject, body string, err error) {
	name, err := textArg(nameArg, "template:")
	if err != nil {
		return "", "", err
	}
	var tpl *stack.Email
	if t != nil {
		tpl = t(name)
	}
	if tpl == nil {
		return "", "", fmt.Errorf("template: there is no email template %q (emails/%s.yaml)", name, name)
	}
	var data *interp.Record
	switch d := dataArg.(type) {
	case nil, interp.Empty:
	case *interp.Record:
		data = d
	default:
		return "", "", fmt.Errorf("data: needs a record, got %s", d.TypeName())
	}
	value := func(path []string) (string, error) {
		var v interp.Value = data
		for i, key := range path {
			r, ok := v.(*interp.Record)
			if !ok || !r.Has(key) {
				where := "data"
				if i > 0 {
					where = strings.Join(path[:i], ".")
				}
				return "", fmt.Errorf("template %q: {{%s}}: %s has no field %q", name, strings.Join(path, "."), where, key)
			}
			v = r.Get(key)
		}
		if _, ok := v.(interp.Empty); ok {
			return "", nil
		}
		return interp.FormatText(v), nil
	}
	if subject, _, err = stack.Fill(tpl.Subject, value); err != nil {
		return "", "", err
	}
	if body, _, err = stack.Fill(tpl.Body, value); err != nil {
		return "", "", err
	}
	return subject, body, nil
}

// addresses reads one address or a list of them.
func addresses(v interp.Value, what string) ([]string, error) {
	var items []interp.Value
	switch v := v.(type) {
	case *interp.List:
		items = v.Elems
	case interp.Empty:
	default:
		items = []interp.Value{v}
	}
	var out []string
	for _, item := range items {
		s, err := textArg(item, what+":")
		if err != nil {
			return nil, err
		}
		a, err := address(s, what)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, nil
}

// address checks one address, which may include a name: "Ada <ada@example.com>".
func address(s, what string) (string, error) {
	a, err := mail.ParseAddress(s)
	if err != nil {
		return "", fmt.Errorf("%s: %q is not an email address", what, s)
	}
	return a.String(), nil
}
