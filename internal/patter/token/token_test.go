package token

import "testing"

func TestLookup(t *testing.T) {
	tests := []struct {
		word string
		want Kind
	}{
		{"set", SET},
		{"with", WITH},
		{"ai", AI},
		{"Set", IDENT}, // case-sensitive
		{"order", IDENT},
		{"record", IDENT},
		{"field", IDENT},
	}
	for _, tt := range tests {
		if got := Lookup(tt.word); got != tt.want {
			t.Errorf("Lookup(%q) = %s, want %s", tt.word, got, tt.want)
		}
	}
}

// TestKeywordTable guards against a keyword constant being added without a
// spelling, and checks the count against the grammar's reserved list (§2.5).
func TestKeywordTable(t *testing.T) {
	n := 0
	for k := keywordBeg + 1; k < keywordEnd; k++ {
		if names[k] == "" {
			t.Errorf("keyword %d has no spelling", int(k))
		}
		if !k.IsKeyword() || k.IsOperator() {
			t.Errorf("%s: IsKeyword/IsOperator wrong", k)
		}
		n++
	}
	if n != 47 {
		t.Errorf("got %d reserved keywords, grammar §2.5 lists 47", n)
	}
	for k := operatorBeg + 1; k < operatorEnd; k++ {
		if names[k] == "" || !k.IsOperator() || k.IsKeyword() {
			t.Errorf("operator %d: missing spelling or wrong class", int(k))
		}
	}
}

func TestStrings(t *testing.T) {
	if got := Kind(-1).String(); got != "Kind(-1)" {
		t.Errorf("Kind(-1).String() = %q", got)
	}
	tok := Token{Kind: IDENT, Lit: "x"}
	if got := tok.String(); got != `IDENT("x")` {
		t.Errorf("Token.String() = %q", got)
	}
	if got := (Token{Kind: SET}).String(); got != "set" {
		t.Errorf("Token.String() = %q", got)
	}
	if got := (Pos{Line: 3, Col: 7}).String(); got != "3:7" {
		t.Errorf("Pos.String() = %q", got)
	}
}
