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
//	environments:                            # optional; chosen with --env or ELMSLEY_ENV
//	  staging:
//	    sources:                             # replace the sources above, by name
//	      billing-db:
//	        url: ${STAGING_BILLING_DB_URL}
//	    ai: { … }                            # replaces the ai section
//
// ${NAME} is replaced by the environment variable NAME in url, header and
// api_key values; a variable that is not set is an error, so a missing secret is
// caught at startup rather than sent as an empty string. Only the chosen
// environment's values are expanded, so another environment's secrets need
// not be set.
package workspace

import (
	"bytes"
	"errors"
	"fmt"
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
	AI      *AI // nil if the file has no ai section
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
	Environments map[string]*environment `yaml:"environments"`
}

// environment overrides the top-level sources (by name) and ai section.
type environment struct {
	Sources map[string]*Source `yaml:"sources"`
	AI      *AI                `yaml:"ai"`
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
	if len(problems) > 0 {
		return nil, fmt.Errorf("%s: %s", path, strings.Join(problems, "; "))
	}
	return ws, nil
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
