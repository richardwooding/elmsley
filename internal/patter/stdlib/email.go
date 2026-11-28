package stdlib

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"sort"
	"strings"

	"github.com/richardwooding/elmsley/internal/patter/interp"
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

// emailArgs are email.send's named arguments, and whether each is required.
var emailArgs = map[string]bool{"to": true, "subject": true, "body": true, "cc": false, "replyTo": false}

func emailFuncs(m Mailer) map[string]builtinFn {
	return map[string]builtinFn{
		// send(to:, subject:, body:, cc:, replyTo:) sends a plain-text email.
		// to and cc take an address or a list of them.
		"send": func(ctx context.Context, pos []interp.Value, named map[string]interp.Value) (interp.Value, error) {
			msg, err := emailMessage(pos, named)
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

func emailMessage(pos []interp.Value, named map[string]interp.Value) (Message, error) {
	if len(pos) > 0 {
		return Message{}, errors.New("takes named arguments: to:, subject:, body:, and optionally cc: and replyTo:")
	}
	var unknown, missing []string
	for name := range named {
		if _, ok := emailArgs[name]; !ok {
			unknown = append(unknown, name)
		}
	}
	for name, required := range emailArgs {
		if _, ok := named[name]; required && !ok {
			missing = append(missing, name+":")
		}
	}
	sort.Strings(unknown)
	sort.Strings(missing)
	if len(unknown) > 0 {
		return Message{}, fmt.Errorf("has no argument named %q", unknown[0])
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
	if msg.Subject, err = textArg(named["subject"], "subject:"); err != nil {
		return Message{}, err
	}
	// A line break would start a new header.
	msg.Subject = strings.Join(strings.Fields(msg.Subject), " ")
	if msg.Body, err = textArg(named["body"], "body:"); err != nil {
		return Message{}, err
	}
	return msg, nil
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
