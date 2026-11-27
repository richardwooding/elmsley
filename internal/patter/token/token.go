// Package token defines the lexical tokens of Patter and their source positions.
//
// See docs/patter-grammar.md §2 for the normative lexical grammar.
package token

import "fmt"

// Kind identifies the lexical class of a token.
type Kind int

const (
	ILLEGAL Kind = iota // invalid input; the lexer records an error
	EOF
	NL // statement terminator (see grammar §2.3)

	IDENT  // ident, including contextual keywords
	NUMBER // 12, 1_000, 3.25
	STRING // "text"

	operatorBeg
	PLUS   // +
	MINUS  // -
	STAR   // *
	SLASH  // /
	AMP    // &
	LT     // <
	GT     // >
	LE     // <=
	GE     // >=
	DOT    // .
	COMMA  // ,
	COLON  // :
	LPAREN // (
	RPAREN // )
	LBRACK // [
	RBRACK // ]
	LBRACE // {
	RBRACE // }
	operatorEnd

	keywordBeg
	AI
	AND
	AS
	ASK
	CATCH
	CONFIRM
	CONTAINS
	DELETE
	EACH
	ELSE
	EMPTY
	END
	EXIT
	FALSE
	FOR
	FROM
	FUNCTION
	GO
	IF
	IN
	IS
	MOD
	NEW
	NEXT
	NOT
	NOTIFY
	OF
	ON
	OR
	PASS
	QUERY
	REPEAT
	REQUEST
	RETURN
	SAVE
	SEND
	SET
	SQL
	THE
	THEN
	THROW
	TIMES
	TO
	TRUE
	TRY
	WHILE
	WITH
	keywordEnd
)

var names = [...]string{
	ILLEGAL: "ILLEGAL",
	EOF:     "EOF",
	NL:      "NL",

	IDENT:  "IDENT",
	NUMBER: "NUMBER",
	STRING: "STRING",

	PLUS:   "+",
	MINUS:  "-",
	STAR:   "*",
	SLASH:  "/",
	AMP:    "&",
	LT:     "<",
	GT:     ">",
	LE:     "<=",
	GE:     ">=",
	DOT:    ".",
	COMMA:  ",",
	COLON:  ":",
	LPAREN: "(",
	RPAREN: ")",
	LBRACK: "[",
	RBRACK: "]",
	LBRACE: "{",
	RBRACE: "}",

	AI:       "ai",
	AND:      "and",
	AS:       "as",
	ASK:      "ask",
	CATCH:    "catch",
	CONFIRM:  "confirm",
	CONTAINS: "contains",
	DELETE:   "delete",
	EACH:     "each",
	ELSE:     "else",
	EMPTY:    "empty",
	END:      "end",
	EXIT:     "exit",
	FALSE:    "false",
	FOR:      "for",
	FROM:     "from",
	FUNCTION: "function",
	GO:       "go",
	IF:       "if",
	IN:       "in",
	IS:       "is",
	MOD:      "mod",
	NEW:      "new",
	NEXT:     "next",
	NOT:      "not",
	NOTIFY:   "notify",
	OF:       "of",
	ON:       "on",
	OR:       "or",
	PASS:     "pass",
	QUERY:    "query",
	REPEAT:   "repeat",
	REQUEST:  "request",
	RETURN:   "return",
	SAVE:     "save",
	SEND:     "send",
	SET:      "set",
	SQL:      "sql",
	THE:      "the",
	THEN:     "then",
	THROW:    "throw",
	TIMES:    "times",
	TO:       "to",
	TRUE:     "true",
	TRY:      "try",
	WHILE:    "while",
	WITH:     "with",
}

// String returns the operator or keyword spelling, or the class name for
// IDENT, NUMBER, STRING and the special kinds.
func (k Kind) String() string {
	if k >= 0 && int(k) < len(names) && names[k] != "" {
		return names[k]
	}
	return fmt.Sprintf("Kind(%d)", int(k))
}

// IsKeyword reports whether k is a reserved keyword.
func (k Kind) IsKeyword() bool { return keywordBeg < k && k < keywordEnd }

// IsOperator reports whether k is an operator or punctuation token.
func (k Kind) IsOperator() bool { return operatorBeg < k && k < operatorEnd }

var keywords map[string]Kind

func init() {
	keywords = make(map[string]Kind, keywordEnd-keywordBeg-1)
	for k := keywordBeg + 1; k < keywordEnd; k++ {
		keywords[names[k]] = k
	}
}

// Lookup returns the keyword kind for word, or IDENT if word is not reserved.
// Patter is case-sensitive, so "If" is an identifier.
func Lookup(word string) Kind {
	if k, ok := keywords[word]; ok {
		return k
	}
	return IDENT
}

// Pos is a position in source text. Line and Col are 1-based; Col counts bytes.
type Pos struct {
	Offset int
	Line   int
	Col    int
}

func (p Pos) String() string { return fmt.Sprintf("%d:%d", p.Line, p.Col) }

// Token is a lexical token. For STRING and NUMBER, Val holds the decoded value
// (escapes resolved, digit separators removed); otherwise it equals Lit.
// NL tokens are synthesised and have an empty Lit.
type Token struct {
	Kind Kind
	Lit  string
	Val  string
	Pos  Pos // first byte
	End  Pos // one past the last byte
}

func (t Token) String() string {
	switch t.Kind {
	case IDENT, NUMBER, STRING, ILLEGAL:
		return fmt.Sprintf("%s(%q)", t.Kind, t.Lit)
	}
	return t.Kind.String()
}
