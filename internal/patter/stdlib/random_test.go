package stdlib

import (
	"math/rand/v2"
	"sort"
	"strings"
	"testing"
)

// seed makes random draw from a seeded generator for the test.
func seed(t *testing.T, s uint64) {
	t.Helper()
	r := rand.New(rand.NewPCG(s, s))
	savedInt, savedFloat := intN, float
	intN, float = r.IntN, r.Float64
	t.Cleanup(func() { intN, float = savedInt, savedFloat })
}

func TestRandomRanges(t *testing.T) {
	seed(t, 1)
	seen := map[string]int{}
	for i := 0; i < 600; i++ {
		seen[eval(t, `random.number(1, 6)`, nil)]++
	}
	if len(seen) != 6 || seen["0"] > 0 || seen["7"] > 0 {
		t.Errorf("dice rolls = %v", seen)
	}
	for i := 0; i < 50; i++ {
		if got := eval(t, `random.number(-3, -3)`, nil); got != "-3" {
			t.Fatalf("number(-3, -3) = %s", got)
		}
		if got := eval(t, `random.pick(["a", "b", "c"])`, nil); got != `"a"` && got != `"b"` && got != `"c"` {
			t.Fatalf("pick = %s", got)
		}
		if eval(t, `random.chance(0)`, nil) != "false" || eval(t, `random.chance(1)`, nil) != "true" {
			t.Fatal("chance(0) or chance(1) was not certain")
		}
	}
}

func TestRandomShuffle(t *testing.T) {
	seed(t, 2)
	// The result is a permutation, and the list given is unchanged.
	got := eval(t, `shuffleKeepsOriginal()`, nil)
	var res [2][]string
	for i, half := range strings.SplitN(strings.Trim(got, "[]"), "],[", 2) {
		res[i] = strings.Split(half, ",")
	}
	if strings.Join(res[0], ",") != `"a","b","c","d","e"` {
		t.Errorf("the original changed: %s", got)
	}
	sorted := append([]string(nil), res[1]...)
	sort.Strings(sorted)
	if strings.Join(sorted, ",") != `"a","b","c","d","e"` {
		t.Errorf("not a permutation: %s", got)
	}
	if eval(t, `random.shuffle(empty)`, nil) != "[]" {
		t.Error("shuffle(empty) is not []")
	}
}

// The same seed gives the same game.
func TestRandomRepeatsWithSeed(t *testing.T) {
	draw := func() string {
		seed(t, 42)
		var out []string
		for i := 0; i < 5; i++ {
			out = append(out, eval(t, `random.number(1, 100)`, nil))
		}
		out = append(out, eval(t, `random.shuffle([1, 2, 3, 4])`, nil), eval(t, `random.chance(0.5)`, nil))
		return strings.Join(out, " ")
	}
	if a, b := draw(), draw(); a != b {
		t.Errorf("same seed, different draws:\n%s\n%s", a, b)
	}
}

func TestRandomErrors(t *testing.T) {
	tests := []struct{ expr, want string }{
		{`random.number(6, 1)`, "error: random.number: min must not be more than max"},
		{`random.number(1, 2.5)`, "error: random.number: max must be a whole number from -1e+15 to 1e+15"},
		{`random.number("1", 2)`, "error: random.number: min must be a number, got text"},
		{`random.pick([])`, "error: random.pick: cannot pick from an empty list"},
		{`random.pick("abc")`, "error: random.pick: needs a list, got text"},
		{`random.chance(1.5)`, "error: random.chance: the probability must be from 0 to 1"},
		{`random.shuffle(3)`, "error: random.shuffle: needs a list, got number"},
	}
	for _, tt := range tests {
		if got := eval(t, tt.expr, nil); got != tt.want {
			t.Errorf("%s:\ngot  %s\nwant %s", tt.expr, got, tt.want)
		}
	}
}
