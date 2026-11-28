package ai

import (
	"os"
	"strings"
	"testing"

	"github.com/richardwooding/elmsley/internal/patter/interp"
)

// TestLive calls the real Claude API, to check that its requests (strict
// tool schemas, structured outputs, fallbacks) are accepted. It costs a
// little money, so it runs only when asked:
//
//	ELMSLEY_TEST_LIVE_AI=1 ANTHROPIC_API_KEY=… go test ./internal/ai -run TestLive -v
//
// or, logged in with the ant CLI:
//
//	env $(ant auth print-credentials --env) ELMSLEY_TEST_LIVE_AI=1 go test ./internal/ai -run TestLive -v
func TestLive(t *testing.T) {
	if os.Getenv("ELMSLEY_TEST_LIVE_AI") == "" {
		t.Skip("set ELMSLEY_TEST_LIVE_AI=1 (and credentials) to call the real API")
	}
	c := New(Config{Model: os.Getenv("ELMSLEY_TEST_AI_MODEL")})

	v, err := c.Ask(ctx, "Is a refund of 900 for a damaged item high or low risk?", interp.NewRecord().Set("amount", interp.Number(900)),
		parseType(t, `one of ["low", "high"]`))
	if err != nil {
		t.Fatalf("ask: %v", err)
	}
	if v != interp.Text("low") && v != interp.Text("high") {
		t.Errorf("ask = %v", v)
	}
	t.Logf("ask ai answered %v", v)

	fix, err := c.Fix(ctx, ScriptContext{Path: "hello.pat", Source: "on start\n  say \"hello\n\nend start\n"}, "")
	if err != nil {
		t.Fatalf("fix: %v", err)
	}
	if fix.Script == "" || fix.Summary == "" {
		t.Errorf("fix = %+v", fix)
	}
	t.Logf("fix: %s\n%s", fix.Summary, fix.Script)

	dir := copyExample(t)
	p, err := c.Author(ctx, dir, "Add a text part to the dashboard card that says how many refunds are pending, and fill it in when the card opens.",
		Focus{Card: "dashboard"}, func(s string) { t.Log("step:", s) }, nil)
	if err != nil {
		t.Fatalf("author: %v", err)
	}
	t.Logf("summary: %s\nchanges:\n  %s\nproblems: %v", p.Summary, strings.Join(p.Changes, "\n  "), p.Diagnostics)
	if len(p.Ops) == 0 {
		t.Error("expected some changes")
	}
}
