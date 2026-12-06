package server

import (
	"context"
	"time"

	"github.com/richardwooding/elmsley/internal/edit"
	"github.com/richardwooding/elmsley/internal/runtime"
	"github.com/richardwooding/elmsley/internal/stack"
)

// previewTimeout bounds drawing one preview, scripts included.
const previewTimeout = 2 * time.Second

// previewer shows the editing tab the AI's working copy after each of its
// edits, at the card it is working on, so the person watches it build.
type previewer struct {
	c      *conn
	target string // the card (or bound background) shown, following the AI
}

// change draws the working copy s after op and sends it. It runs inside the
// agent's loop, so s holds still; nothing of s is kept.
func (p *previewer) change(ctx context.Context, s *stack.Stack, op edit.Op, res edit.Result) {
	p.follow(s, op, res)
	v := previewView(ctx, s, p.target, p.c)
	if v == nil {
		return
	}
	var changed []string
	if part := res.Part; part != "" {
		changed = []string{part}
	} else if op.Part != "" {
		changed = []string{op.Part}
	}
	p.c.send(ctx, outMsg{Type: "aiPreview", View: v, Changed: changed})
}

// follow moves the preview to where op happened: its card, or its
// background (a bound one's first record, or a card that uses an unbound
// one). Ops elsewhere (sources, theme, emails) leave it where it is.
func (p *previewer) follow(s *stack.Stack, op edit.Op, res edit.Result) {
	switch {
	case res.Card != "" && s.Card(res.Card) != nil:
		p.target = res.Card
	case op.Card != "" && s.Card(op.Card) != nil:
		p.target = op.Card
	case op.Background != "":
		b := s.Background(op.Background)
		if b == nil {
			break
		}
		if b.IsBound() {
			p.target = b.ID
			break
		}
		if c := s.Card(p.target); c != nil && c.Background == b.ID {
			break
		}
		for _, c := range s.Cards {
			if c.Background == b.ID {
				p.target = c.ID
				break
			}
		}
	}
	if s.Card(p.target) == nil && (s.Background(p.target) == nil || !s.Background(p.target).IsBound()) {
		p.target = s.Start
		if s.Card(p.target) == nil && len(s.Cards) > 0 {
			p.target = s.Cards[0].ID
		}
	}
}

// previewView runs s on its sample data and returns the view at target.
// Scripts run as they would, but dialogs are cancelled and nothing reaches
// databases or mail; a script that fails in a half-built stack doesn't stop
// the preview.
func previewView(ctx context.Context, s *stack.Stack, target string, c *conn) *runtime.View {
	rt, err := runtime.New(s, runtime.NewMemStore(s))
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, previewTimeout)
	defer cancel()
	sess, _ := rt.NewSession(ctx, quietClient{}, c.user)
	if sess == nil {
		return nil
	}
	if target != "" {
		sess.GoToCard(ctx, target)
	}
	v, err := sess.View(ctx)
	if err != nil {
		return nil
	}
	return v
}

// quietClient answers a preview's dialogs as a person pressing Cancel, and
// keeps its notifications to itself.
type quietClient struct{}

func (quietClient) Notify(context.Context, string) error              { return nil }
func (quietClient) Ask(context.Context, string) (string, bool, error) { return "", false, nil }
func (quietClient) Confirm(context.Context, string) (bool, error)     { return false, nil }
