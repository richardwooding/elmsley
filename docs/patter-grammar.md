# Patter — Formal Grammar

Version 0.1 (draft). This document is normative for the lexer and parser.
Runtime semantics (evaluation, message dispatch) are in
[patter-semantics.md](patter-semantics.md); only the semantic rules the parser and checker
depend on are stated here.

## 1. Notation

The grammar uses the EBNF dialect of the Go specification:

```
Production  = name "=" [ Expression ] "." .
Expression  = Term { "|" Term } .
Term        = Factor { Factor } .
Factor      = name | token [ "…" token ] | Group | Option | Repetition .
Group       = "(" Expression ")" .
Option      = "[" Expression "]" .
Repetition  = "{" Expression "}" .
```

Lower-case production names are lexical tokens. `"quoted"` text is a literal
token. Contextual keywords (§2.5) are written in quotes like keywords; the parser
matches them against identifier tokens by spelling.

## 2. Lexical structure

### 2.1 Source

Source text is UTF-8. Patter is **case-sensitive**; all keywords are lower case.
Indentation is not significant (`elmsley fmt` normalises to two spaces).

### 2.2 Comments

`--` starts a comment that runs to the end of the line. There is no block comment.
Because `--` always begins a comment, double negation must be written `-(-x)`.

### 2.3 Newlines and line continuation

Statements are terminated by newlines. The lexer emits a `NL` token for each line
break, collapsing runs of blank and comment-only lines into one `NL`.

A line break is **not** emitted as `NL` (the statement continues) when any of:

1. it occurs inside `(` `)`, `[` `]`, or `{` `}`;
2. the last token on the line is a **trailing continuation token**:

   ```
   +  -  *  /  &  <  >  <=  >=  ,  .  :
   and  or  not  is  in  contains  mod  to  with  from  as  of
   ```

3. the first token on the next line is a **leading continuation token**:

   ```
   +  -  *  /  &  and  or  mod  with  from  as
   ```

   None of these can begin a statement, so this is unambiguous.

`then` is deliberately not a continuation token: it ends an `if` header.

Query clauses get one further, parser-level rule (§5.6).

```patter
set button "Refund".visible to
  field "Type" is "refund"
  and the user.role is "approver"
```

### 2.4 Tokens

```
letter        = "A" … "Z" | "a" … "z" | "_" .
digit         = "0" … "9" .

ident         = letter { letter | digit } .   /* excluding reserved keywords */
name          = ident | keyword .             /* any word, incl. reserved */

number        = digits [ "." digits ] .
digits        = digit { [ "_" ] digit } .

string        = `"` { char | escape } `"` .
char          = /* any Unicode code point except `"`, `\`, and newline */ .
escape        = `\` ( `"` | `\` | "n" | "t" | "r" | "u{" hexdigit { hexdigit } "}" ) .
hexdigit      = digit | "A" … "F" | "a" … "f" .
```

Numbers have no sign (unary `-` is an operator), no exponent, and no hex form.
Strings cannot span lines; join with `&` across a continuation.

Operators and punctuation:

```
+  -  *  /  &  <  >  <=  >=  .  ,  :  (  )  [  ]  {  }
```

There is no `=` token. Equality is `is`.

### 2.5 Keywords

**Reserved keywords** cannot be used as identifiers:

```
ai        and       as        ask       catch     confirm   contains
delete    each      else      empty     end       exit      false
for       from      function  go        if        in        is
mod       new       next      not       notify    of        on
or        pass      query     repeat    request   return    save
send      set       sql       the       then      throw     times
to        true      try       while     with
```

Reserved keywords are still allowed wherever the grammar says `name` rather than
`ident`: after `.` (`email.send`), as argument labels (`to:`), as record-literal
keys, and as record-shape fields. Those positions are unambiguous.

Where a reserved keyword appears as a handler, function, parameter, loop or
error variable name, or as the variable a `set` assigns (`set each to 1`), the
parser says the word is reserved and suggests another name.

**Contextual keywords** are ordinary identifiers everywhere except the specific
grammar positions noted in brackets. A variable may be called `order`, `record`, or
`field` without conflict.

```
a an                      [after "is" / "is not": type test]
current record card
  stack background
  user date time target   [after "the"]
field button table chart
  image text embed
  card background stack   [part kind, when directly followed by a string]
first previous last       [after "go"]
where order by limit
  offset asc desc         [query clauses]
get post put patch        [HTTP method, after "request"]
text number boolean date
  record any list one     [type positions]
```

## 3. Source files

A `.pat` file contains only handler and function definitions. There are no
top-level statements, globals, or imports in v0.1.

```
File        = { NL } { Definition { NL } } EOF .
Definition  = Handler | Function .

Handler     = "on" ident [ Params ] NL Block "end" ident .
Function    = "function" ident [ Params ] NL Block "end" ident .

Params      = Param { "," Param } .
Param       = ident [ ":" Type ] .

Block       = { Statement NL } .
```

The `ident` after `end` must equal the definition's name (parser error otherwise).
Handler names are message names (`click`, `openCard`, `beforeSave`, or custom).
A file may not define two handlers or two functions with the same name.

## 4. Statements

```
Statement   = SetStmt
            | IfStmt
            | RepeatStmt
            | ExitStmt
            | NextStmt
            | ReturnStmt
            | SendStmt
            | PassStmt
            | GoStmt
            | SaveStmt
            | DeleteStmt
            | NotifyStmt
            | TryStmt
            | ThrowStmt
            | CallStmt .
```

### 4.1 Assignment

```
SetStmt     = "set" Target "to" Expr .
Target      = PostfixExpr .
```

`Target` is parsed as a `PostfixExpr`; the checker accepts only:

- a variable (`ident`) — declares it on first assignment, scoped to the handler;
- a record field (`x.f`, `x.f.g`) or list element (`xs[i]`);
- a part (`field "Total"`) — sets the part's value;
- a part property (`button "Refund".visible`).

Built-ins (`the …`), calls, and literals are not assignable.

### 4.2 Control flow

```
IfStmt      = "if" Expr "then" NL Block
              { "else" "if" Expr "then" NL Block }
              [ "else" NL Block ]
              "end" "if" .

RepeatStmt  = "repeat" RepeatHead NL Block "end" "repeat" .
RepeatHead  = "for" "each" ident "in" Expr
            | "while" Expr
            | Expr "times" .

ExitStmt    = "exit" "repeat" .
NextStmt    = "next" "repeat" .
ReturnStmt  = "return" [ Expr ] .
```

There is no single-line `if`; every `if` closes with `end if`.
`exit repeat` and `next repeat` are only valid inside a `repeat` body.
`return` with a value is only valid in a `function`.

### 4.3 Messages and navigation

```
SendStmt    = "send" ident [ "with" ArgList ] [ "to" Expr ] .
PassStmt    = "pass" .
GoStmt      = "go" ( "to" Expr | "next" | "first" | "previous" | "last" ) .
```

`send` without `to` targets the current card. The `to` expression must be a part,
card, background, or stack reference. `go to` accepts a card reference (`go to card named place` for a computed one) or a record
of a bound background (navigates to that record's card). `pass` is only valid in a
handler.

### 4.4 Records

```
SaveStmt    = "save" Expr .
DeleteStmt  = "delete" Expr .
```

New records are created with the `new record in` expression (§5.6), not a
statement, so they can be assigned and filled before `save`.

### 4.5 Feedback and errors

```
NotifyStmt  = "notify" Expr .
TryStmt     = "try" NL Block "catch" ident NL Block "end" "try" .
ThrowStmt   = "throw" Expr .
```

### 4.6 Call statements

```
CallStmt    = PostfixExpr .
```

An expression statement is only allowed if it is a call (its outermost postfix
operation is `( … )`). `total + 1` on its own line is a parse error.

## 5. Expressions

### 5.1 Precedence

From lowest to highest:

| Level | Operators | Associativity |
|---|---|---|
| 1 | `or` | left |
| 2 | `and` | left |
| 3 | `not` (prefix) | — |
| 4 | `is`, `is not`, `<`, `>`, `<=`, `>=`, `contains`, `is in`, `is not in`, `is a`, `is not a` | **none** |
| 5 | `&` | left |
| 6 | `+`, `-` | left |
| 7 | `*`, `/`, `mod` | left |
| 8 | `-` (prefix) | — |
| 9 | `.f`, `[i]`, `(args)` | left (postfix) |

Comparisons do not chain: `a < b < c` is a parse error.

```
Expr        = OrExpr .
OrExpr      = AndExpr { "or" AndExpr } .
AndExpr     = NotExpr { "and" NotExpr } .
NotExpr     = "not" NotExpr | CmpExpr .

CmpExpr     = ConcatExpr [ CmpTail ] .
CmpTail     = CmpOp ConcatExpr
            | "is" [ "not" ] ( "a" | "an" ) Type .
CmpOp       = "is" [ "not" ] [ "in" ]
            | "<" | ">" | "<=" | ">="
            | "contains" .

ConcatExpr  = AddExpr { "&" AddExpr } .
AddExpr     = MulExpr { ( "+" | "-" ) MulExpr } .
MulExpr     = UnaryExpr { ( "*" | "/" | "mod" ) UnaryExpr } .
UnaryExpr   = "-" UnaryExpr | PostfixExpr .

PostfixExpr = Primary { Selector | Index | Call } .
Selector    = "." name .
Index       = "[" Expr "]" .
Call        = "(" [ ArgList ] ")" .

ArgList     = Arg { "," Arg } [ "," ] .
Arg         = [ name ":" ] Expr .
```

In an `ArgList`, positional arguments must precede named ones. A `name` followed by
`:` is a label (two-token lookahead).

In `CmpTail`, `is [not] a|an` starts a type test only if the following token can
begin a `Type`; otherwise `a`/`an` is an identifier (`x is a` compares with a
variable called `a`).

### 5.2 Primary expressions

```
Primary     = Literal
            | ident
            | "(" Expr ")"
            | BuiltIn
            | PartRef
            | QueryExpr
            | SqlExpr
            | RequestExpr
            | AskAiExpr
            | AskExpr
            | ConfirmExpr
            | NewRecordExpr .
```

Disambiguation: an `ident` whose spelling is a part kind and which is immediately
followed by a `string`, or by the identifier `named` and then a token that can
start a `Primary`, is a `PartRef`; otherwise it is a plain identifier.

### 5.3 Literals

```
Literal     = number | string | "true" | "false" | "empty"
            | ListLit | RecordLit .

ListLit     = "[" [ Expr { "," Expr } [ "," ] ] "]" .
RecordLit   = "{" [ Entry { "," Entry } [ "," ] ] "}" .
Entry       = ( name | string ) ":" Expr .
```

`empty` is the single "no value" literal: the empty string, an absent field, a
cancelled dialog. `x is empty` is the idiomatic test.

### 5.4 Built-ins

```
BuiltIn     = "the" BuiltInName .
BuiltInName = "current" ( "record" | "card" | "background" | "stack" )
            | "user" | "date" | "time" | "target" .
```

`the` is only valid here. `the target` is the object that originally received the
message being handled.

### 5.5 Part references

```
PartRef     = PartKind ( string | "named" Primary ) .
PartKind    = "field" | "button" | "table" | "chart" | "image" | "text" | "embed" | "audio" | "video"
            | "card" | "background" | "stack" .
```

The string is the part's label or ID, resolved statically against the enclosing
card and background. With `named`, the name is computed: the `Primary` (an
identifier, a literal, or an expression in parentheses) is evaluated when the
reference runs, and must be text or a number (written as text, so `card named 3`
is the card with ID `3`). It is an error if it names nothing:
`button named ("cell-" & n)`, `go to card named place`. Any selector applies to
the reference, not the name: `button named ("cell-" & n).label` is the button's
label. (`text (x)` without `named` stays a call to the `text` conversion.) In a value context a part reference evaluates to the part's
value; `.ident` after a part reference accesses a **part property**
(`.visible`, `.enabled`, `.label`, `.tone` on buttons and text, `.selection`, …), never a field of its value.

### 5.6 Data

```
QueryExpr   = "query" string
              [ "where" Expr ]
              [ "order" "by" OrderItem { "," OrderItem } ]
              [ "limit" Expr ]
              [ "offset" Expr ] .
OrderItem   = ident [ "asc" | "desc" ] .

SqlExpr     = "sql" string [ "with" Expr ] [ "from" string ] .

RequestExpr = "request" Method Expr "from" string [ "with" Expr ] .
Method      = "get" | "post" | "put" | "patch" | "delete" .

NewRecordExpr = "new" "record" "in" string .
```

**Clause continuation.** While parsing a `QueryExpr`, the parser consumes an `NL`
if the next token is `where`, `limit`, `offset`, or the pair `order by`, so each
clause may start its own line. Consequence: a statement directly after a query
cannot be a call to a function named `where`, `limit`, or `offset`.

Rules the grammar enforces by construction:

- The background name in `query` and `new record in`, the source name in `sql` and
  `request`, and **the SQL text itself** must be string literals. SQL cannot be
  built by concatenation, so injection through `sql` is impossible; values go in
  `with` as a list bound to `$1, $2, …`.
- In a `where` clause, a bare identifier that names a column of the queried
  background refers to that column. If it also names a local variable, the checker
  reports an ambiguity error; rename the variable.
- `where` expressions are compiled to parameterised SQL (Postgres) or rejected by the
  checker if they use operations the source cannot express.
- The `request` path is relative to the source's declared base URL; absolute URLs
  are a checker error. For `get`/`delete`, `with` supplies query parameters; for
  other methods, it is the JSON body.

### 5.7 Dialogs and AI

```
AskAiExpr   = "ask" "ai" Expr [ "with" Expr ] [ "as" Type ] .
AskExpr     = "ask" Expr .
ConfirmExpr = "confirm" Expr .
```

`ask` returns the entered text, or `empty` if cancelled. `confirm` returns a
boolean. `ask ai` returns `text` unless `as` constrains it; the runtime validates
the model's output against the type and throws on mismatch.

## 6. Types

Types appear in parameter annotations, `is a` tests, and `ask ai … as`.

```
Type        = "text" | "number" | "boolean" | "date" | "record" | "any"
            | "list" "of" Type
            | "one" "of" ListLit
            | RecordShape .
RecordShape = "{" ShapeField { "," ShapeField } [ "," ] "}" .
ShapeField  = name ":" Type .
```

`one of [...]` requires a list literal of `text` or `number` literals.

## 7. Example

```patter
-- background.pat for "Refund Request"

on openCard
  set refund to the current record
  set history to query "refund-request"
    where customerId is refund.customerId and id is not refund.id
    order by createdAt desc
    limit 10
  set table "History" to history
  set button "Approve".enabled to refund.status is "pending"
end openCard

on click
  if the target is not button "Approve" then
    pass
  end if

  set refund to the current record
  if refund.amount > 500 and the user.role is not "manager" then
    notify "Refunds over 500 need a manager"
    return
  end if

  if not confirm("Approve refund of " & refund.amount & "?") then
    return
  end if

  try
    set result to request post "/refunds" from "payments"
      with {orderId: refund.orderId, amount: refund.amount}
    set refund.status to "approved"
    set refund.paymentRef to result.id
    set refund.approvedBy to the user.email
    save refund
    email.send(to: refund.customerEmail, template: "refund-approved", data: refund)
    notify "Refund approved"
  catch err
    notify "Payment failed: " & err.message
  end try
end click

on beforeSave
  set refund to the current record
  if refund.status is "approved" and refund.paymentRef is empty then
    throw "Approved refunds need a payment reference"
  end if
end beforeSave

function riskLabel r: record
  set label to ask ai "Rate the fraud risk of this refund" with r
    as one of ["low", "medium", "high"]
  return label
end riskLabel
```

## 8. Decisions made in this grammar

These were not settled in DESIGN.md §9 and are open to revision:

1. **Case-sensitive, lower-case keywords.** HyperTalk was case-insensitive; one
   spelling per keyword is easier to diff, format, and generate.
2. **No `=` operator.** `is` is the only equality, including inside `where`.
3. **Library commands are calls.** Standard-library operations use namespaced calls
   with named arguments (`email.send(to: …, template: …)`) rather than bespoke
   English syntax. This keeps the grammar small and fixed; only the core
   (assignment, control flow, messaging, data, dialogs, AI) gets English syntax.
   It also removes an ambiguity in the earlier sketch, where
   `send email to x` collided with `send <message> to <object>`.
4. **HTTP via `request <method> <path> from <source>`**, one form for all methods.
5. **Records are created by expression** (`new record in "…"`), not statement.
6. **Literal-only SQL, source, and background names**, enforced by the grammar.
7. **Indexing is 0-based** (`xs[0]`), matching the developer audience. HyperTalk's
   1-based `item 1 of` style is not supported.
8. **Contextual keywords** keep common nouns (`order`, `record`, `field`, `text`,
   `date`) usable as variable names.
9. **No top-level statements, globals, or imports** in v0.1.
