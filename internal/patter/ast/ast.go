// Package ast declares the syntax tree for Patter source files.
//
// Node shapes follow docs/patter-grammar.md. Every node records the span of
// source it was parsed from; Pos is its first byte and End is one past its
// last byte.
package ast

import "github.com/richardwooding/elmsley/internal/patter/token"

// Node is any syntax tree node.
type Node interface {
	Pos() token.Pos
	End() token.Pos
}

// Expr is an expression node.
type Expr interface {
	Node
	exprNode()
}

// Stmt is a statement node.
type Stmt interface {
	Node
	stmtNode()
}

// Type is a type expression (grammar §6).
type Type interface {
	Node
	typeNode()
}

// Span is embedded in every node to record its source extent.
type Span struct {
	Start token.Pos
	Stop  token.Pos
}

func (s Span) Pos() token.Pos { return s.Start }
func (s Span) End() token.Pos { return s.Stop }

// ---------------------------------------------------------------------------
// Files and definitions

// File is a parsed .pat file.
type File struct {
	Span
	Defs     []*Def
	Comments []*Comment // all comments, in source order
}

// Comment is a `--` comment. Text excludes the leading "--".
type Comment struct {
	Span
	Text string
}

// DefKind distinguishes message handlers from functions.
type DefKind int

const (
	HandlerDef  DefKind = iota // on name … end name
	FunctionDef                // function name … end name
)

// Def is a handler or function definition.
type Def struct {
	Span
	Kind   DefKind
	Name   *Ident
	Params []*Param
	Body   []Stmt
}

// Param is a parameter with an optional type annotation.
type Param struct {
	Span
	Name *Ident
	Type Type // nil if unannotated
}

// ---------------------------------------------------------------------------
// Statements

type (
	// SetStmt is `set Target to Value`.
	SetStmt struct {
		Span
		Target Expr
		Value  Expr
	}

	// IfStmt is `if … then … {else if …} [else …] end if`.
	IfStmt struct {
		Span
		Clauses []*IfClause // the `if` and each `else if`, in order
		HasElse bool
		ElsePos token.Pos // position of the final `else`, if HasElse
		Else    []Stmt
	}

	// RepeatStmt is any form of `repeat … end repeat`.
	RepeatStmt struct {
		Span
		Kind RepeatKind
		Var  *Ident // RepeatForEach only
		X    Expr   // the list, the while condition, or the count
		Body []Stmt
	}

	// ExitRepeatStmt is `exit repeat`.
	ExitRepeatStmt struct{ Span }

	// NextRepeatStmt is `next repeat`.
	NextRepeatStmt struct{ Span }

	// ReturnStmt is `return [Value]`.
	ReturnStmt struct {
		Span
		Value Expr // nil if absent
	}

	// SendStmt is `send Message [with Args] [to Target]`.
	SendStmt struct {
		Span
		Message *Ident
		Args    []*Arg
		Target  Expr // nil means the current card
	}

	// PassStmt is `pass`.
	PassStmt struct{ Span }

	// GoStmt is `go to Dest` or `go next|first|previous|last`.
	GoStmt struct {
		Span
		Dir  GoDir
		Dest Expr // GoTo only
	}

	// SaveStmt is `save X`.
	SaveStmt struct {
		Span
		X Expr
	}

	// DeleteStmt is `delete X`.
	DeleteStmt struct {
		Span
		X Expr
	}

	// NotifyStmt is `notify X`.
	NotifyStmt struct {
		Span
		X Expr
	}

	// TryStmt is `try … catch ErrVar … end try`.
	TryStmt struct {
		Span
		Body     []Stmt
		CatchPos token.Pos // position of `catch`
		ErrVar   *Ident
		Catch    []Stmt
	}

	// ThrowStmt is `throw X`.
	ThrowStmt struct {
		Span
		X Expr
	}

	// CallStmt is a call used as a statement.
	CallStmt struct {
		Span
		Call *CallExpr
	}

	// BadStmt stands in for a statement that failed to parse.
	BadStmt struct{ Span }
)

// IfClause is one condition and its body.
type IfClause struct {
	Span
	Cond Expr
	Body []Stmt
}

// RepeatKind is the form of a repeat loop.
type RepeatKind int

const (
	RepeatForEach RepeatKind = iota // repeat for each Var in X
	RepeatWhile                     // repeat while X
	RepeatTimes                     // repeat X times
)

// GoDir is the navigation form of a go statement.
type GoDir int

const (
	GoTo GoDir = iota
	GoNext
	GoPrevious
	GoFirst
	GoLast
)

var goDirNames = [...]string{GoTo: "to", GoNext: "next", GoPrevious: "previous", GoFirst: "first", GoLast: "last"}

func (d GoDir) String() string { return goDirNames[d] }

func (*SetStmt) stmtNode()        {}
func (*IfStmt) stmtNode()         {}
func (*RepeatStmt) stmtNode()     {}
func (*ExitRepeatStmt) stmtNode() {}
func (*NextRepeatStmt) stmtNode() {}
func (*ReturnStmt) stmtNode()     {}
func (*SendStmt) stmtNode()       {}
func (*PassStmt) stmtNode()       {}
func (*GoStmt) stmtNode()         {}
func (*SaveStmt) stmtNode()       {}
func (*DeleteStmt) stmtNode()     {}
func (*NotifyStmt) stmtNode()     {}
func (*TryStmt) stmtNode()        {}
func (*ThrowStmt) stmtNode()      {}
func (*CallStmt) stmtNode()       {}
func (*BadStmt) stmtNode()        {}

// ---------------------------------------------------------------------------
// Expressions

type (
	// Ident is an identifier.
	Ident struct {
		Span
		Name string
	}

	// NumberLit is a number literal.
	NumberLit struct {
		Span
		Raw   string // as written, e.g. "1_000"
		Value float64
	}

	// StringLit is a string literal.
	StringLit struct {
		Span
		Value string // escapes resolved
	}

	// BoolLit is `true` or `false`.
	BoolLit struct {
		Span
		Value bool
	}

	// EmptyLit is `empty`.
	EmptyLit struct{ Span }

	// ListLit is `[a, b, …]`.
	ListLit struct {
		Span
		Elems []Expr
	}

	// RecordLit is `{k: v, …}`.
	RecordLit struct {
		Span
		Entries []*Entry
	}

	// ParenExpr is `( X )`.
	ParenExpr struct {
		Span
		X Expr
	}

	// BuiltIn is `the …`.
	BuiltIn struct {
		Span
		Name BuiltInName
	}

	// PartRef is `field "Total"`, `button "Approve"`, `card "Dashboard"`,
	// etc., or with a name computed at run time, `button named ("cell-" & n)`.
	PartRef struct {
		Span
		Kind     string // part kind, e.g. "field"
		Name     string // label or ID; "" when NameExpr is set
		NameExpr Expr   // `named X`: the name, evaluated at run time
	}

	// UnaryExpr is `- X` or `not X`.
	UnaryExpr struct {
		Span
		Op Op // OpNeg or OpNot
		X  Expr
	}

	// BinaryExpr is `X Op Y`.
	BinaryExpr struct {
		Span
		Op Op
		X  Expr
		Y  Expr
	}

	// TypeTest is `X is [not] a Type`.
	TypeTest struct {
		Span
		X    Expr
		Not  bool
		Type Type
	}

	// SelectorExpr is `X.Name`.
	SelectorExpr struct {
		Span
		X    Expr
		Name *Ident
	}

	// IndexExpr is `X[Index]`.
	IndexExpr struct {
		Span
		X     Expr
		Index Expr
	}

	// CallExpr is `Fun(Args)`.
	CallExpr struct {
		Span
		Fun  Expr
		Args []*Arg
	}

	// QueryExpr is `query "background" [where …] [order by …] [limit …] [offset …]`.
	QueryExpr struct {
		Span
		Background *StringLit
		Where      Expr // nil if absent
		OrderBy    []*OrderItem
		Limit      Expr // nil if absent
		Offset     Expr // nil if absent
	}

	// SQLExpr is `sql "text" [with Args] [from "source"]`.
	SQLExpr struct {
		Span
		Query  *StringLit
		Args   Expr       // nil if absent
		Source *StringLit // nil means the stack's default source
	}

	// RequestExpr is `request method Path from "source" [with Data]`.
	RequestExpr struct {
		Span
		Method string // get, post, put, patch, delete
		Path   Expr
		Source *StringLit
		Data   Expr // nil if absent
	}

	// AskAIExpr is `ask ai Prompt [with Context] [as Type]`.
	AskAIExpr struct {
		Span
		Prompt  Expr
		Context Expr // nil if absent
		As      Type // nil if absent
	}

	// AskExpr is `ask Prompt`.
	AskExpr struct {
		Span
		Prompt Expr
	}

	// ConfirmExpr is `confirm Prompt`.
	ConfirmExpr struct {
		Span
		Prompt Expr
	}

	// NewRecordExpr is `new record in "background"`.
	NewRecordExpr struct {
		Span
		Background *StringLit
	}

	// BadExpr stands in for an expression that failed to parse.
	BadExpr struct{ Span }
)

// Entry is a record literal entry.
type Entry struct {
	Span
	Key   string
	Value Expr
}

// Arg is a call or send argument. Label is empty for positional arguments.
type Arg struct {
	Span
	Label string
	Value Expr
}

// OrderItem is a column in an `order by` clause.
type OrderItem struct {
	Span
	Column *Ident
	Desc   bool
}

// BuiltInName identifies a `the …` built-in.
type BuiltInName int

const (
	CurrentRecord BuiltInName = iota
	CurrentCard
	CurrentBackground
	CurrentStack
	User
	Date
	Time
	Target
)

var builtInNames = [...]string{
	CurrentRecord:     "current record",
	CurrentCard:       "current card",
	CurrentBackground: "current background",
	CurrentStack:      "current stack",
	User:              "user",
	Date:              "date",
	Time:              "time",
	Target:            "target",
}

// String returns the words after `the`, e.g. "current record".
func (b BuiltInName) String() string { return builtInNames[b] }

// Op is a unary or binary operator.
type Op int

const (
	OpOr Op = iota
	OpAnd
	OpNot
	OpIs
	OpIsNot
	OpLt
	OpGt
	OpLe
	OpGe
	OpContains
	OpIn
	OpNotIn
	OpConcat
	OpAdd
	OpSub
	OpMul
	OpDiv
	OpMod
	OpNeg
)

var opNames = [...]string{
	OpOr:       "or",
	OpAnd:      "and",
	OpNot:      "not",
	OpIs:       "is",
	OpIsNot:    "is not",
	OpLt:       "<",
	OpGt:       ">",
	OpLe:       "<=",
	OpGe:       ">=",
	OpContains: "contains",
	OpIn:       "is in",
	OpNotIn:    "is not in",
	OpConcat:   "&",
	OpAdd:      "+",
	OpSub:      "-",
	OpMul:      "*",
	OpDiv:      "/",
	OpMod:      "mod",
	OpNeg:      "-",
}

// String returns the operator as written in source.
func (o Op) String() string { return opNames[o] }

func (*Ident) exprNode()         {}
func (*NumberLit) exprNode()     {}
func (*StringLit) exprNode()     {}
func (*BoolLit) exprNode()       {}
func (*EmptyLit) exprNode()      {}
func (*ListLit) exprNode()       {}
func (*RecordLit) exprNode()     {}
func (*ParenExpr) exprNode()     {}
func (*BuiltIn) exprNode()       {}
func (*PartRef) exprNode()       {}
func (*UnaryExpr) exprNode()     {}
func (*BinaryExpr) exprNode()    {}
func (*TypeTest) exprNode()      {}
func (*SelectorExpr) exprNode()  {}
func (*IndexExpr) exprNode()     {}
func (*CallExpr) exprNode()      {}
func (*QueryExpr) exprNode()     {}
func (*SQLExpr) exprNode()       {}
func (*RequestExpr) exprNode()   {}
func (*AskAIExpr) exprNode()     {}
func (*AskExpr) exprNode()       {}
func (*ConfirmExpr) exprNode()   {}
func (*NewRecordExpr) exprNode() {}
func (*BadExpr) exprNode()       {}

// ---------------------------------------------------------------------------
// Types

type (
	// NamedType is text, number, boolean, date, record, or any.
	NamedType struct {
		Span
		Name string
	}

	// ListType is `list of Elem`.
	ListType struct {
		Span
		Elem Type
	}

	// OneOfType is `one of [ … ]`.
	OneOfType struct {
		Span
		Options *ListLit
	}

	// ShapeType is `{ name: Type, … }`.
	ShapeType struct {
		Span
		Fields []*ShapeField
	}

	// BadType stands in for a type that failed to parse.
	BadType struct{ Span }
)

// ShapeField is a field of a record shape.
type ShapeField struct {
	Span
	Name string
	Type Type
}

func (*NamedType) typeNode() {}
func (*ListType) typeNode()  {}
func (*OneOfType) typeNode() {}
func (*ShapeType) typeNode() {}
func (*BadType) typeNode()   {}
