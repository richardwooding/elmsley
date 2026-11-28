package ai

import (
	"math"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/v2"
)

func TestUsage(t *testing.T) {
	var u Usage
	if got := u.String(); got != "0 requests, 0 tokens in, 0 out, under $0.01" {
		t.Errorf("empty: %s", got)
	}
	// Opus 5.5: $4 in, $20 out, $0.20 cache reads, cache writes at 1.25× input.
	u.add("claude-opus-5-5", anthropic.BetaUsage{InputTokens: 2000, CacheCreationInputTokens: 8000, OutputTokens: 1000})
	u.add("claude-opus-5-5", anthropic.BetaUsage{InputTokens: 1500, CacheReadInputTokens: 8000, OutputTokens: 500})
	want := (3500*4 + 8000*5 + 8000*0.20 + 1500*20) / 1e6
	if u.Requests != 2 || u.InputTokens != 3500 || u.CacheWriteTokens != 8000 || u.CacheReadTokens != 8000 || u.OutputTokens != 1500 || math.Abs(u.CostUSD-want) > 1e-12 {
		t.Errorf("usage = %+v, want cost %f", u, want)
	}
	if got := u.String(); got != "2 requests, 19,500 tokens in (8,000 from cache), 1,500 out, about $0.09" {
		t.Errorf("string: %s", got)
	}

	// A model without a price is counted but not priced.
	u.add("claude-future-9", anthropic.BetaUsage{InputTokens: 10, OutputTokens: 1})
	if !u.Unpriced || u.String() != "3 requests, 19,510 tokens in (8,000 from cache), 1,501 out, at least $0.09" {
		t.Errorf("unpriced: %+v %s", u, u)
	}
	var v Usage
	v.add("claude-future-9", anthropic.BetaUsage{InputTokens: 1_234_567})
	if got := v.String(); got != "1 request, 1,234,567 tokens in, 0 out, cost unknown" {
		t.Errorf("only unpriced: %s", got)
	}
}
