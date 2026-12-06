package ai

import (
	"fmt"
	"strings"

	"github.com/anthropics/anthropic-sdk-go/v2"
)

// Usage is what one AI feature call used: the requests it made, their
// tokens, and an estimated cost.
type Usage struct {
	Requests         int     `json:"requests"`
	InputTokens      int64   `json:"inputTokens"` // not counting cache reads and writes
	CacheReadTokens  int64   `json:"cacheReadTokens"`
	CacheWriteTokens int64   `json:"cacheWriteTokens"`
	OutputTokens     int64   `json:"outputTokens"`
	CostUSD          float64 `json:"costUSD"` // estimate, from list prices
	// Unpriced is set when a request used a model missing from the price
	// list; CostUSD then covers only the others.
	Unpriced bool `json:"unpriced,omitempty"`
	// WebSearches counts the authoring agent's web searches, priced in
	// CostUSD at webSearchPrice each.
	WebSearches int64 `json:"webSearches,omitempty"`
}

// webSearchPrice is the list price of one web search ($10 per 1,000).
const webSearchPrice = 0.01

// price is a model's list price in US dollars per million tokens.
type price struct{ in, out, cacheRead float64 }

// prices are list prices for the models Elmsley is likely to use. Cache
// writes are billed at 1.25× input (the 5-minute cache Elmsley asks for).
// Haiku 5.5 costs more for prompts over 100K tokens; its lower price is
// used, as Elmsley's prompts are far smaller.
var prices = map[string]price{
	"claude-fable-5-1":  {10, 50, 0.25},
	"claude-mythos-5-1": {10, 50, 0.25},
	"claude-fable-5":    {10, 50, 1},
	"claude-opus-5-5":   {4, 20, 0.20},
	"claude-opus-5":     {5, 25, 0.50},
	"claude-sonnet-5-5": {2, 10, 0.20},
	"claude-sonnet-5":   {2, 10, 0.20},
	"claude-haiku-5-5":  {0.10, 0.50, 0.01},
}

// add counts one response, priced by the model that served it (which may
// be a fallback model).
func (u *Usage) add(model string, m anthropic.BetaUsage) {
	u.Requests++
	u.InputTokens += m.InputTokens
	u.CacheReadTokens += m.CacheReadInputTokens
	u.CacheWriteTokens += m.CacheCreationInputTokens
	u.OutputTokens += m.OutputTokens
	u.WebSearches += m.ServerToolUse.WebSearchRequests
	u.CostUSD += float64(m.ServerToolUse.WebSearchRequests) * webSearchPrice
	p, ok := prices[model]
	if !ok {
		u.Unpriced = true
		return
	}
	u.CostUSD += (float64(m.InputTokens)*p.in +
		float64(m.CacheCreationInputTokens)*p.in*1.25 +
		float64(m.CacheReadInputTokens)*p.cacheRead +
		float64(m.OutputTokens)*p.out) / 1e6
}

// String summarises usage for a log line, e.g.
// "3 requests, 12,840 tokens in (9,200 from cache), 1,204 out, about $0.05".
func (u Usage) String() string {
	in := u.InputTokens + u.CacheReadTokens + u.CacheWriteTokens
	s := fmt.Sprintf("%d %s, %s tokens in", u.Requests, plural(u.Requests, "request", "requests"), commas(in))
	if u.CacheReadTokens > 0 {
		s += fmt.Sprintf(" (%s from cache)", commas(u.CacheReadTokens))
	}
	s += fmt.Sprintf(", %s out, ", commas(u.OutputTokens))
	if u.WebSearches > 0 {
		s += fmt.Sprintf("%d %s, ", u.WebSearches, plural(int(u.WebSearches), "web search", "web searches"))
	}
	switch {
	case u.Unpriced && u.CostUSD == 0:
		s += "cost unknown"
	case u.Unpriced:
		s += fmt.Sprintf("at least $%.2f", u.CostUSD)
	case u.CostUSD < 0.005:
		s += "under $0.01"
	default:
		s += fmt.Sprintf("about $%.2f", u.CostUSD)
	}
	return s
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func commas(n int64) string {
	s := fmt.Sprint(n)
	var b strings.Builder
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	return b.String()
}
