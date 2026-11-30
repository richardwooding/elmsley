package mcp

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/richardwooding/elmsley/internal/patter/interp"
	"github.com/richardwooding/elmsley/internal/runtime"
)

// Token is a bearer token an agent presents over HTTP, and who it acts as.
type Token struct {
	Name   string // in logs; becomes the session's user ID
	Secret string
	User   *interp.Record // `the user` for the agent's scripts
}

// SessionTimeout closes HTTP sessions idle this long.
const SessionTimeout = 30 * time.Minute

// NewHTTPHandler serves rt's stack over MCP's Streamable HTTP transport to
// agents presenting one of tokens as "Authorization: Bearer …". The server
// is live (opts.Live is set): it follows edits to the stack.
//
// Requests from other origins are refused, as the browser WebSocket's are,
// and the SDK refuses requests to localhost under another host name (DNS
// rebinding). Each session belongs to the token that started it: the
// token's name is its user ID, and the SDK refuses the session's requests
// with any other token.
func NewHTTPHandler(rt *runtime.Runtime, opts Options, tokens []Token) (http.Handler, error) {
	h, _, err := newHTTPHandler(rt, opts, tokens)
	return h, err
}

func newHTTPHandler(rt *runtime.Runtime, opts Options, tokens []Token) (http.Handler, *handlers, error) {
	if len(tokens) == 0 {
		return nil, nil, errors.New("no tokens: add agents to the mcp section of elmsley.yaml")
	}
	opts.Live = true
	opts.Users = map[string]*interp.Record{}
	for _, t := range tokens {
		if t.Name == "" || t.Secret == "" || t.User == nil {
			return nil, nil, fmt.Errorf("token %q is incomplete", t.Name)
		}
		if opts.Users[t.Name] != nil {
			return nil, nil, fmt.Errorf("token %q is listed twice", t.Name)
		}
		opts.Users[t.Name] = t.User
	}
	hs, err := newHandlers(rt, opts)
	if err != nil {
		return nil, nil, err
	}
	srv := hs.srv
	verify := func(_ context.Context, presented string, _ *http.Request) (*auth.TokenInfo, error) {
		// Compare with every token, so the time taken does not say which matched.
		found := ""
		for _, t := range tokens {
			if subtle.ConstantTimeCompare([]byte(presented), []byte(t.Secret)) == 1 {
				found = t.Name
			}
		}
		if found == "" {
			return nil, auth.ErrInvalidToken
		}
		return &auth.TokenInfo{UserID: found}, nil
	}
	h := sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return srv },
		&sdk.StreamableHTTPOptions{SessionTimeout: SessionTimeout})
	authed := auth.RequireBearerToken(verify, &auth.RequireBearerTokenOptions{AllowMissingExpiration: true})(h)
	return http.NewCrossOriginProtection().Handler(authed), hs, nil
}
