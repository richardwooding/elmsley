// Package workspace reads elmsley.yaml: the connection details for the data
// sources stacks refer to by name. Stacks never hold connection details or
// secrets; the workspace does, and secrets come from the environment.
//
//	sources:
//	  billing-db:
//	    url: ${BILLING_DB_URL}              # postgres connection string
//	  payments:
//	    url: https://payments.example.com/api
//	    headers:
//	      Authorization: Bearer ${PAYMENTS_TOKEN}
//	    timeout: 10s                         # rest only; default 30s
//	ai:                                      # optional; for the AI features
//	  model: claude-opus-5-5                 # default
//	  api_key: ${ANTHROPIC_API_KEY}          # default: the Anthropic SDK's usual lookup
//	email:                                   # optional; without it, email.send only logs
//	  from: Refunds <refunds@example.com>    # the sender of every message
//	  smtp:
//	    host: smtp.example.com
//	    port: 587                            # default 587, or 465 with tls: implicit
//	    username: ${SMTP_USERNAME}           # optional
//	    password: ${SMTP_PASSWORD}
//	    tls: starttls                        # default; or implicit, or none (local relays only)
//	mcp:                                     # optional; agents over HTTP at /mcp on serve
//	  tokens:
//	    - name: ops-agent                    # in logs; lower-case kebab-case
//	      token: ${OPS_AGENT_TOKEN}          # at least 32 characters, e.g. openssl rand -hex 32
//	      role: user                         # `the user.role` for this agent; default user
//	      email: ops-agent@example.com       # `the user.email`; optional
//	environments:                            # optional; chosen with --env or ELMSLEY_ENV
//	  staging:
//	    sources:                             # replace the sources above, by name
//	      billing-db:
//	        url: ${STAGING_BILLING_DB_URL}
//	    ai: { … }                            # replaces the ai section
//	    email: { … }                         # replaces the email section
//	    mcp: { … }                           # replaces the mcp section
//
// ${NAME} is replaced by the environment variable NAME in url, header,
// api_key, email and mcp token values; a variable that is not set is an error, so a missing secret is
// caught at startup rather than sent as an empty string. Only the chosen
// environment's values are expanded, so another environment's secrets need
// not be set.
package workspace

import (
	"bytes"
	"errors"
	"fmt"
	"net/mail"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

// Workspace is a loaded elmsley.yaml.
type Workspace struct {
	Path    string
	Env     string // the environment chosen, or "" for the top-level settings
	Sources map[string]*Source
	AI      *AI    // nil if the file has no ai section
	Email   *Email // nil if the file has no email section
	MCP     *MCP   // nil if the file has no mcp section
}

// MCP lists the agents that may use stacks over HTTP.
type MCP struct {
	Tokens []*Token `yaml:"tokens"`
}

// Token is a bearer token an agent presents, and who it acts as.
type Token struct {
	Name  string `yaml:"name"`
	Token string `yaml:"token"`
	Role  string `yaml:"role,omitempty"`
	Email string `yaml:"email,omitempty"`
}

// MinTokenLength is the shortest token accepted.
const MinTokenLength = 32

// Email configures email.send.
type Email struct {
	From string `yaml:"from"`
	SMTP *SMTP  `yaml:"smtp"`
}

// SMTP is the mail server email goes through.
type SMTP struct {
	Host     string `yaml:"host"`
	Port     int    `yaml:"port,omitempty"`
	Username string `yaml:"username,omitempty"`
	Password string `yaml:"password,omitempty"`
	TLS      string `yaml:"tls,omitempty"` // starttls (default), implicit or none
}

// AI configures the AI features.
type AI struct {
	Model  string `yaml:"model,omitempty"`
	APIKey string `yaml:"api_key,omitempty"`
}

// Source is how to reach one data source.
type Source struct {
	URL     string            `yaml:"url"`
	Headers map[string]string `yaml:"headers,omitempty"`
	Timeout time.Duration     `yaml:"timeout,omitempty"`
}

type file struct {
	Sources      map[string]*Source      `yaml:"sources"`
	AI           *AI                     `yaml:"ai"`
	Email        *Email                  `yaml:"email"`
	MCP          *MCP                    `yaml:"mcp"`
	Environments map[string]*environment `yaml:"environments"`
}

// environment overrides the top-level sources (by name) and the ai and
// email sections.
type environment struct {
	Sources map[string]*Source `yaml:"sources"`
	AI      *AI                `yaml:"ai"`
	Email   *Email             `yaml:"email"`
	MCP     *MCP               `yaml:"mcp"`
}

var envRef = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)

// Load reads a workspace file for environment env ("" for the top-level
// settings alone), expanding ${NAME} from lookup (os.LookupEnv if nil).
func Load(path, env string, lookup func(string) (string, bool)) (*Workspace, error) {
	if lookup == nil {
		lookup = os.LookupEnv
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var f file
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("%s: %s", path, strings.TrimPrefix(err.Error(), "yaml: "))
	}

	if env != "" {
		e, ok := f.Environments[env]
		if !ok {
			names := make([]string, 0, len(f.Environments))
			for n := range f.Environments {
				names = append(names, n)
			}
			sort.Strings(names)
			defined := "it defines none"
			if len(names) > 0 {
				defined = "it defines " + strings.Join(names, ", ")
			}
			return nil, fmt.Errorf("%s: no environment %q (%s)", path, env, defined)
		}
		if e != nil {
			merged := map[string]*Source{}
			for name, src := range f.Sources {
				merged[name] = src
			}
			for name, src := range e.Sources {
				merged[name] = src
			}
			f.Sources = merged
			if e.AI != nil {
				f.AI = e.AI
			}
			if e.Email != nil {
				f.Email = e.Email
			}
			if e.MCP != nil {
				f.MCP = e.MCP
			}
		}
	}
	ws := &Workspace{Path: path, Env: env, Sources: map[string]*Source{}}
	var problems []string
	names := make([]string, 0, len(f.Sources))
	for name := range f.Sources {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		src := f.Sources[name]
		if src == nil || src.URL == "" {
			problems = append(problems, fmt.Sprintf("source %q: url is required", name))
			continue
		}
		expand := func(what, s string) string {
			return envRef.ReplaceAllStringFunc(s, func(ref string) string {
				v, ok := lookup(envRef.FindStringSubmatch(ref)[1])
				if !ok {
					problems = append(problems, fmt.Sprintf("source %q: %s uses %s, which is not set", name, what, ref))
				}
				return v
			})
		}
		out := &Source{URL: expand("url", src.URL), Timeout: src.Timeout}
		if len(src.Headers) > 0 {
			out.Headers = map[string]string{}
			for k, v := range src.Headers {
				out.Headers[k] = expand("header "+k, v)
			}
		}
		ws.Sources[name] = out
	}
	if f.AI != nil {
		ws.AI = &AI{Model: f.AI.Model, APIKey: envRef.ReplaceAllStringFunc(f.AI.APIKey, func(ref string) string {
			v, ok := lookup(envRef.FindStringSubmatch(ref)[1])
			if !ok {
				problems = append(problems, fmt.Sprintf("ai: api_key uses %s, which is not set", ref))
			}
			return v
		})}
	}
	if f.Email != nil {
		ws.Email = loadEmail(f.Email, lookup, &problems)
	}
	if f.MCP != nil {
		ws.MCP = loadMCP(f.MCP, lookup, &problems)
	}
	if len(problems) > 0 {
		return nil, fmt.Errorf("%s: %s", path, strings.Join(problems, "; "))
	}
	return ws, nil
}

// loadEmail expands and checks the email section.
func loadEmail(e *Email, lookup func(string) (string, bool), problems *[]string) *Email {
	problem := func(format string, args ...any) { *problems = append(*problems, fmt.Sprintf(format, args...)) }
	expand := func(what, s string) string {
		return envRef.ReplaceAllStringFunc(s, func(ref string) string {
			v, ok := lookup(envRef.FindStringSubmatch(ref)[1])
			if !ok {
				problem("email: %s uses %s, which is not set", what, ref)
			}
			return v
		})
	}
	out := &Email{From: expand("from", e.From)}
	if out.From == "" {
		problem("email: from is required")
	} else if _, err := mail.ParseAddress(out.From); err != nil {
		problem("email: from %q is not an email address", out.From)
	}
	if e.SMTP == nil || e.SMTP.Host == "" {
		problem("email: smtp.host is required")
		return out
	}
	s := e.SMTP
	out.SMTP = &SMTP{Host: expand("smtp.host", s.Host), Port: s.Port, Username: expand("smtp.username", s.Username),
		Password: expand("smtp.password", s.Password), TLS: s.TLS}
	switch s.TLS {
	case "", "starttls", "implicit":
	case "none":
		if out.SMTP.Username != "" && !isLocal(out.SMTP.Host) {
			problem("email: tls: none would send the password unencrypted; use it only for a relay on this machine")
		}
	default:
		problem("email: smtp.tls must be starttls, implicit or none, not %q", s.TLS)
	}
	if s.Port < 0 || s.Port > 65535 {
		problem("email: smtp.port %d is not a port number", s.Port)
	}
	if out.SMTP.Username != "" && out.SMTP.Password == "" {
		problem("email: smtp.password is required with a username")
	}
	return out
}

var tokenName = regexp.MustCompile(`^[a-z][a-z0-9]*(-[a-z0-9]+)*$`)

// loadMCP expands and checks the mcp section.
func loadMCP(m *MCP, lookup func(string) (string, bool), problems *[]string) *MCP {
	problem := func(format string, args ...any) { *problems = append(*problems, fmt.Sprintf(format, args...)) }
	out := &MCP{}
	names, secrets := map[string]bool{}, map[string]bool{}
	for i, t := range m.Tokens {
		if t == nil {
			problem("mcp: token %d is empty", i+1)
			continue
		}
		what := fmt.Sprintf("token %d", i+1)
		if t.Name != "" {
			what = fmt.Sprintf("token %q", t.Name)
		}
		switch {
		case t.Name == "":
			problem("mcp: %s: name is required", what)
		case !tokenName.MatchString(t.Name):
			problem("mcp: %s: names must be lower-case kebab-case, like ops-agent", what)
		case names[t.Name]:
			problem("mcp: %s is listed twice", what)
		}
		names[t.Name] = true
		missing := false
		secret := envRef.ReplaceAllStringFunc(t.Token, func(ref string) string {
			v, ok := lookup(envRef.FindStringSubmatch(ref)[1])
			if !ok {
				missing = true
				problem("mcp: %s: token uses %s, which is not set", what, ref)
			}
			return v
		})
		switch {
		case missing:
		case t.Token == "":
			problem("mcp: %s: token is required", what)
		case !envRef.MatchString(t.Token):
			problem("mcp: %s: write the token as ${NAME}, read from the environment, not in the file", what)
		case len(secret) < MinTokenLength:
			problem("mcp: %s: the token must be at least %d characters; make one with: openssl rand -hex 32", what, MinTokenLength)
		case secrets[secret]:
			problem("mcp: %s: two agents have the same token", what)
		}
		secrets[secret] = true
		role := t.Role
		if role == "" {
			role = "user"
		}
		out.Tokens = append(out.Tokens, &Token{Name: t.Name, Token: secret, Role: role, Email: t.Email})
	}
	return out
}

func isLocal(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

// ErrNoSource is returned by Source for a name the workspace does not define.
var ErrNoSource = errors.New("not defined in the workspace")

// Source returns the named source.
func (w *Workspace) Source(name string) (*Source, error) {
	if s := w.Sources[name]; s != nil {
		return s, nil
	}
	return nil, fmt.Errorf("source %q: %w (%s)", name, ErrNoSource, w.Path)
}
