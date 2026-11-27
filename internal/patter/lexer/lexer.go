// Package lexer converts Patter source text into tokens.
//
// It implements docs/patter-grammar.md §2, including the newline rules of
// §2.3: line breaks become NL tokens except inside brackets, after a trailing
// continuation token, or before a leading continuation token. Runs of blank
// and comment-only lines collapse into one NL, leading line breaks are
// dropped, and a final NL is supplied before EOF if the source lacks one.
//
// The lexer never stops at an error. Invalid input yields ILLEGAL tokens and
// an entry in Errors, so tools such as the language server can keep going.
// Comments are not returned as tokens; they are collected for the formatter.
package lexer

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/richardwooding/elmsley/internal/patter/token"
)

// Error is a lexical error at a source position.
type Error struct {
	Pos token.Pos
	Msg string
}

func (e Error) Error() string { return fmt.Sprintf("%s: %s", e.Pos, e.Msg) }

// Comment is a `--` comment. Text excludes the leading "--".
type Comment struct {
	Pos  token.Pos
	Text string
}

// Lexer produces tokens from a source buffer. The zero value is not usable;
// call New.
type Lexer struct {
	src []byte

	off       int // current read offset
	line      int // current line, 1-based
	lineStart int // offset of the first byte of the current line

	depth  int        // bracket nesting: ( [ {
	prev   token.Kind // kind of the last token returned
	queued *token.Token

	errs     []Error
	comments []Comment
}

// New returns a lexer for src. A leading UTF-8 byte order mark is skipped.
func New(src []byte) *Lexer {
	l := &Lexer{src: src, line: 1, prev: token.NL}
	if len(src) >= 3 && src[0] == 0xEF && src[1] == 0xBB && src[2] == 0xBF {
		l.off = 3
		l.lineStart = 3
	}
	return l
}

// Tokenize lexes all of src, returning every token up to and including EOF.
func Tokenize(src []byte) ([]token.Token, []Error) {
	l := New(src)
	var toks []token.Token
	for {
		t := l.Next()
		toks = append(toks, t)
		if t.Kind == token.EOF {
			return toks, l.Errors()
		}
	}
}

// Errors returns the errors found so far.
func (l *Lexer) Errors() []Error { return l.errs }

// Comments returns the comments found so far, in source order.
func (l *Lexer) Comments() []Comment { return l.comments }

// Next returns the next token. After EOF it keeps returning EOF.
func (l *Lexer) Next() token.Token {
	if l.queued != nil {
		t := *l.queued
		l.queued = nil
		l.prev = t.Kind
		return t
	}
	if l.prev == token.EOF {
		p := l.pos()
		return token.Token{Kind: token.EOF, Pos: p, End: p}
	}

	sawNL, nlPos := l.skipSpace()
	tok := l.scan()

	needNL := false
	switch {
	case l.prev == token.NL:
		// Never emit two NLs in a row, or one at the start of the file.
	case tok.Kind == token.EOF:
		needNL = true
	case sawNL && l.depth == 0 && !trailing[l.prev] && !leading[tok.Kind]:
		needNL = true
	}

	l.track(tok.Kind)
	if needNL {
		if !sawNL {
			nlPos = tok.Pos
		}
		l.queued = &tok
		l.prev = token.NL
		return token.Token{Kind: token.NL, Pos: nlPos, End: nlPos}
	}
	l.prev = tok.Kind
	return tok
}

// trailing holds the tokens after which a line break continues the statement
// (grammar §2.3 rule 2).
var trailing = kindSet(
	token.PLUS, token.MINUS, token.STAR, token.SLASH, token.AMP,
	token.LT, token.GT, token.LE, token.GE,
	token.COMMA, token.DOT, token.COLON,
	token.AND, token.OR, token.NOT, token.IS, token.IN, token.CONTAINS,
	token.MOD, token.TO, token.WITH, token.FROM, token.AS, token.OF,
)

// leading holds the tokens before which a line break continues the statement
// (grammar §2.3 rule 3).
var leading = kindSet(
	token.PLUS, token.MINUS, token.STAR, token.SLASH, token.AMP,
	token.AND, token.OR, token.MOD, token.WITH, token.FROM, token.AS,
)

func kindSet(kinds ...token.Kind) map[token.Kind]bool {
	m := make(map[token.Kind]bool, len(kinds))
	for _, k := range kinds {
		m[k] = true
	}
	return m
}

// track updates bracket depth. Unbalanced closers are left for the parser to
// report; depth never goes negative.
func (l *Lexer) track(k token.Kind) {
	switch k {
	case token.LPAREN, token.LBRACK, token.LBRACE:
		l.depth++
	case token.RPAREN, token.RBRACK, token.RBRACE:
		if l.depth > 0 {
			l.depth--
		}
	}
}

func (l *Lexer) pos() token.Pos {
	return token.Pos{Offset: l.off, Line: l.line, Col: l.off - l.lineStart + 1}
}

func (l *Lexer) errorf(p token.Pos, format string, args ...any) {
	l.errs = append(l.errs, Error{Pos: p, Msg: fmt.Sprintf(format, args...)})
}

// newline consumes a line break at l.off: "\n", "\r\n", or a lone "\r".
func (l *Lexer) newline() {
	if l.src[l.off] == '\r' && l.off+1 < len(l.src) && l.src[l.off+1] == '\n' {
		l.off++
	}
	l.off++
	l.line++
	l.lineStart = l.off
}

// skipSpace skips whitespace and comments, reporting whether a line break was
// crossed and the position of the first one.
func (l *Lexer) skipSpace() (sawNL bool, nlPos token.Pos) {
	for l.off < len(l.src) {
		switch c := l.src[l.off]; {
		case c == ' ' || c == '\t':
			l.off++
		case c == '\n' || c == '\r':
			if !sawNL {
				sawNL, nlPos = true, l.pos()
			}
			l.newline()
		case c == '-' && l.off+1 < len(l.src) && l.src[l.off+1] == '-':
			p := l.pos()
			start := l.off + 2
			for l.off < len(l.src) && l.src[l.off] != '\n' && l.src[l.off] != '\r' {
				l.off++
			}
			l.comments = append(l.comments, Comment{Pos: p, Text: string(l.src[start:l.off])})
		default:
			return sawNL, nlPos
		}
	}
	return sawNL, nlPos
}

func isLetter(c byte) bool { return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || c == '_' }
func isDigit(c byte) bool  { return '0' <= c && c <= '9' }
func isHex(c byte) bool    { return isDigit(c) || 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F' }

func (l *Lexer) scan() token.Token {
	start := l.pos()
	if l.off >= len(l.src) {
		return token.Token{Kind: token.EOF, Pos: start, End: start}
	}

	c := l.src[l.off]
	switch {
	case isLetter(c):
		return l.scanWord(start)
	case isDigit(c):
		return l.scanNumber(start)
	case c == '"':
		return l.scanString(start)
	}

	kind := token.ILLEGAL
	l.off++
	switch c {
	case '+':
		kind = token.PLUS
	case '-':
		kind = token.MINUS
	case '*':
		kind = token.STAR
	case '/':
		kind = token.SLASH
	case '&':
		kind = token.AMP
	case '.':
		kind = token.DOT
	case ',':
		kind = token.COMMA
	case ':':
		kind = token.COLON
	case '(':
		kind = token.LPAREN
	case ')':
		kind = token.RPAREN
	case '[':
		kind = token.LBRACK
	case ']':
		kind = token.RBRACK
	case '{':
		kind = token.LBRACE
	case '}':
		kind = token.RBRACE
	case '<':
		kind = token.LT
		if l.off < len(l.src) && l.src[l.off] == '=' {
			l.off++
			kind = token.LE
		}
	case '>':
		kind = token.GT
		if l.off < len(l.src) && l.src[l.off] == '=' {
			l.off++
			kind = token.GE
		}
	case '=':
		l.errorf(start, "unexpected '='; use `set x to …` to assign and `is` to compare")
	case '!':
		if l.off < len(l.src) && l.src[l.off] == '=' {
			l.off++
		}
		l.errorf(start, "unexpected '!'; use `is not` or `not`")
	default:
		l.off-- // re-read as a whole rune for the message
		r, size := utf8.DecodeRune(l.src[l.off:])
		l.off += size
		if r == utf8.RuneError && size == 1 {
			l.errorf(start, "invalid UTF-8 encoding")
		} else {
			l.errorf(start, "invalid character %U %q", r, r)
		}
	}
	return l.token(kind, start)
}

func (l *Lexer) token(kind token.Kind, start token.Pos) token.Token {
	lit := string(l.src[start.Offset:l.off])
	return token.Token{Kind: kind, Lit: lit, Val: lit, Pos: start, End: l.pos()}
}

func (l *Lexer) scanWord(start token.Pos) token.Token {
	for l.off < len(l.src) && (isLetter(l.src[l.off]) || isDigit(l.src[l.off])) {
		l.off++
	}
	t := l.token(token.IDENT, start)
	t.Kind = token.Lookup(t.Lit)
	return t
}

// scanNumber scans digits [ "." digits ], where digits may contain single
// underscores between digits. A "." not followed by a digit is left for the
// next token, so `1.x` lexes as NUMBER DOT IDENT.
func (l *Lexer) scanNumber(start token.Pos) token.Token {
	ok := l.scanDigits()
	if l.off+1 < len(l.src) && l.src[l.off] == '.' && isDigit(l.src[l.off+1]) {
		l.off++
		ok = l.scanDigits() && ok
	}
	if l.off < len(l.src) && isLetter(l.src[l.off]) {
		// Letters glued to a number: absorb them so the error is reported once.
		p := l.pos()
		for l.off < len(l.src) && (isLetter(l.src[l.off]) || isDigit(l.src[l.off])) {
			l.off++
		}
		l.errorf(p, "invalid character in number %q", string(l.src[start.Offset:l.off]))
		ok = false
	}
	t := l.token(token.NUMBER, start)
	if !ok {
		t.Kind = token.ILLEGAL
	}
	t.Val = strings.ReplaceAll(t.Lit, "_", "")
	return t
}

// scanDigits scans digit { [ "_" ] digit } starting at a digit. It reports an
// error for "__" or a trailing "_" and returns false.
func (l *Lexer) scanDigits() bool {
	ok := true
	l.off++ // first digit
	for l.off < len(l.src) {
		c := l.src[l.off]
		if isDigit(c) {
			l.off++
			continue
		}
		if c == '_' {
			if l.off+1 < len(l.src) && isDigit(l.src[l.off+1]) {
				l.off += 2
				continue
			}
			l.errorf(l.pos(), "'_' must separate two digits")
			ok = false
			for l.off < len(l.src) && l.src[l.off] == '_' {
				l.off++
			}
			continue
		}
		break
	}
	return ok
}

// scanString scans a double-quoted string. On an unterminated string it
// reports an error and returns what it read as a STRING, so parsing can
// continue on the next line.
func (l *Lexer) scanString(start token.Pos) token.Token {
	l.off++ // opening quote
	var val strings.Builder
	for {
		if l.off >= len(l.src) || l.src[l.off] == '\n' || l.src[l.off] == '\r' {
			l.errorf(start, "unterminated string")
			break
		}
		c := l.src[l.off]
		if c == '"' {
			l.off++
			break
		}
		if c == '\\' {
			l.scanEscape(&val)
			continue
		}
		r, size := utf8.DecodeRune(l.src[l.off:])
		if r == utf8.RuneError && size == 1 {
			l.errorf(l.pos(), "invalid UTF-8 encoding in string")
		}
		val.WriteRune(r)
		l.off += size
	}
	t := l.token(token.STRING, start)
	t.Val = val.String()
	return t
}

// scanEscape scans an escape sequence at l.off (a backslash) and appends its
// value to val.
func (l *Lexer) scanEscape(val *strings.Builder) {
	p := l.pos()
	l.off++ // backslash
	if l.off >= len(l.src) || l.src[l.off] == '\n' || l.src[l.off] == '\r' {
		return // reported as unterminated string by the caller
	}
	c := l.src[l.off]
	l.off++
	switch c {
	case '"':
		val.WriteByte('"')
	case '\\':
		val.WriteByte('\\')
	case 'n':
		val.WriteByte('\n')
	case 't':
		val.WriteByte('\t')
	case 'r':
		val.WriteByte('\r')
	case 'u':
		l.scanUnicodeEscape(p, val)
	default:
		l.off-- // re-read as a whole rune for the message
		r, size := utf8.DecodeRune(l.src[l.off:])
		l.off += size
		l.errorf(p, "unknown escape sequence \\%c", r)
	}
}

// scanUnicodeEscape scans the "{hex}" part of a \u{…} escape.
func (l *Lexer) scanUnicodeEscape(p token.Pos, val *strings.Builder) {
	if l.off >= len(l.src) || l.src[l.off] != '{' {
		l.errorf(p, `\u must be followed by {hex digits}, e.g. \u{1F600}`)
		return
	}
	l.off++
	hexStart := l.off
	for l.off < len(l.src) && isHex(l.src[l.off]) {
		l.off++
	}
	digits := string(l.src[hexStart:l.off])
	if l.off >= len(l.src) || l.src[l.off] != '}' {
		l.errorf(p, `unterminated \u{…} escape`)
		return
	}
	l.off++
	if digits == "" || len(digits) > 6 {
		l.errorf(p, `\u{…} needs 1 to 6 hex digits`)
		return
	}
	var r rune
	for i := 0; i < len(digits); i++ {
		r = r<<4 | rune(hexVal(digits[i]))
	}
	if r > utf8.MaxRune || 0xD800 <= r && r <= 0xDFFF {
		l.errorf(p, `\u{%s} is not a valid Unicode code point`, digits)
		return
	}
	val.WriteRune(r)
}

func hexVal(c byte) byte {
	switch {
	case isDigit(c):
		return c - '0'
	case 'a' <= c && c <= 'f':
		return c - 'a' + 10
	default:
		return c - 'A' + 10
	}
}
