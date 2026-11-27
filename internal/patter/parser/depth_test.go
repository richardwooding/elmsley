package parser

import (
	"strings"
	"testing"
	"time"
)

func TestDepthLimit(t *testing.T) {
	huge := 100_000
	tests := []struct {
		name string
		expr string
	}{
		{"nested parens", strings.Repeat("(", huge) + "1" + strings.Repeat(")", huge)},
		{"nested lists", strings.Repeat("[", huge) + strings.Repeat("]", huge)},
		{"not chain", strings.Repeat("not ", huge) + "true"},
		{"minus chain", strings.Repeat("- ", huge) + "1"},
		{"plus chain", "1" + strings.Repeat(" + 1", huge)},
		{"concat chain", `"a"` + strings.Repeat(` & "a"`, huge)},
		{"and chain", "true" + strings.Repeat(" and true", huge)},
		{"mul chain", "1" + strings.Repeat(" * 1", huge)},
		{"selector chain", "a" + strings.Repeat(".b", huge)},
		{"call chain", "f" + strings.Repeat("()", huge)},
		{"type nesting", "x is a " + strings.Repeat("list of ", huge) + "text"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := "on t\n  set x to " + tt.expr + "\nend t\n"
			start := time.Now()
			f, errs := ParseFile([]byte(src))
			if elapsed := time.Since(start); elapsed > 2*time.Second {
				t.Errorf("took %v", elapsed)
			}
			if len(errs) == 0 || !strings.Contains(errs[0].Msg, "too deeply nested (more than 256 levels)") {
				t.Fatalf("errors = %v", errs)
			}
			// The handler itself still parses and closes properly.
			if len(f.Defs) != 1 || f.Defs[0].Name.Name != "t" {
				t.Errorf("defs = %d", len(f.Defs))
			}
		})
	}
}

func TestDepthLimitBlocks(t *testing.T) {
	n := 1000
	var b strings.Builder
	b.WriteString("on t\n")
	for i := 0; i < n; i++ {
		b.WriteString("if x then\n")
	}
	b.WriteString("pass\n")
	for i := 0; i < n; i++ {
		b.WriteString("end if\n")
	}
	b.WriteString("end t\n")

	start := time.Now()
	_, errs := ParseFile([]byte(b.String()))
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Errorf("took %v", elapsed)
	}
	if len(errs) == 0 || !strings.Contains(errs[0].Msg, "too deeply nested") {
		t.Fatalf("first error = %v", errs[:min(1, len(errs))])
	}
}

func TestDepthWithinLimit(t *testing.T) {
	// Realistic depths are unaffected, including long-ish chains.
	src := "on t\n  set x to " + strings.Repeat("(", 100) + "1" + strings.Repeat(")", 100) +
		"\n  set y to 1" + strings.Repeat(" + 1", 200) + "\nend t\n"
	if _, errs := ParseFile([]byte(src)); len(errs) > 0 {
		t.Fatal(errs)
	}
}
