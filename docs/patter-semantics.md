# Patter — Runtime Semantics

Version 0.1 (draft). Companion to [patter-grammar.md](patter-grammar.md). Describes
what the interpreter (`internal/patter/interp`) does. Items marked **(decision)**
were chosen while building the interpreter and confirmed in review on
2026-11-28 (issue #6).

## 1. Values

| Type | Notes |
|---|---|
| `empty` | The single "no value". |
| `number` | 64-bit float. Integral values print without `.0`. |
| `text` | Unicode string. `length` counts characters, not bytes. |
| `boolean` | `true` / `false`. |
| `date` | A point in time, or a calendar day. `the date` is today, a calendar day (prints `2026-11-27`); `the time` is now (prints RFC 3339). Calendar days, whether from `the date`, `date.parse` or data, compare equal when they are the same day, whatever the server's time zone. |
| `list` | Ordered, mutable. |
| `record` | Named fields, mutable, keeps insertion order. |

**Lists and records are shared by reference (decision).** `set b to a` makes `b` and
`a` the same record, so `set customer to the current record` followed by
`set customer.status to …` changes the current record, which is what `save`
expects.

## 2. Objects (cards, backgrounds, stacks, parts)

Objects come from part references (`field "Total"`, or with a name computed at
run time, `button named ("cell-" & n)`), `the current card`, and `the target`. **An object stands for its value wherever a value is needed
(decision):** in arithmetic, `&`, conditions, arguments, list/record literals, and
when assigned to a variable. So `set total to field "Total"` stores the field's
current value, not the field.

Objects stay objects in these positions:

- `.property` access: `button "Refund".visible`
- the target of `set`: `set field "Total" to 0`
- `send … to`, `go to`
- `is` / `is not` when **both** sides are objects, which compares identity:
  `the target is button "Approve"`

## 3. Equality and comparison

- `is` never converts between types (decision): `"1" is 1` is false, and
  `"a" is "A"` is false (comparisons are case-sensitive).
- `empty` equals `""`, `[]` and `{}`, so `rows is empty` works for an empty query
  result.
- Lists compare element by element; records compare by fields regardless of
  order.
- `<`, `>`, `<=`, `>=` work on two numbers, two texts (by code point) or two
  dates; anything else is an error.
- `contains`: text in text (substring), value in list (by `is`), field name in
  record. `empty contains x` is false. `x is in y` is `y contains x`.

## 4. Operators

- `+ - * /` need two numbers. Division by zero is an error, as is a result too
  large to represent.
- `mod` is floored (decision): the result has the sign of the divisor, so
  `-7 mod 3` is `2`.
- `&` converts both sides to text: numbers as above, `empty` as `""`, lists and
  records as JSON.
- `and`, `or` and `not` need booleans. `and`/`or` short-circuit.
- Conditions (`if`, `repeat while`) must be booleans (decision): there is no
  "truthiness", so `if count then` is an error. Write `if count > 0 then`.

## 5. Access

- `r.field` on a missing field is `empty`, and so is any field of `empty`
  (decision), so `r.address.city` is `empty` when there is no address. The checker
  catches misspelled field names wherever the record's background is known
  (§13).
- `xs[i]` is 0-based; the index must be a whole number in range, or it is an
  error. `r["key"]` reads a field by computed name.
- `.length` works on lists and text.

## 6. Variables, handlers and functions

- Variables are local to one handler or function call. There are no globals.
  `set` creates a variable on first use; reading one that was never set is an
  error.
- Arguments bind positionally, then by name (`f(1, rate: 2)`). Missing
  parameters are `empty`; extra or unknown arguments are errors. Annotated
  parameters (`n: number`) are checked on entry.
- A function call looks for the function in the calling script, then in each
  script further out along the message path, then among the built-ins. A card
  script cannot see functions in a button script.
- A function without `return` returns `empty`.

## 7. Messages

A message travels the chain of scripts innermost first (part → card →
background → stack). The first handler for it runs. `pass` stops that handler
and continues the search with the next script, using the same arguments. A
message nobody handles is silently ignored.

`send m to obj` dispatches along `obj`'s chain; without `to`, along the current
card's. Inside the handler, `the target` is the object the message was sent to.

Clicking a button sends it `click`. Clicking a table row (or pressing Enter on
a focused one) sends the table `click` with that row, a record, as its
argument, so `on click row` / `go to row` / `end click` opens the record a
query returned. Rows are shown as clickable only when the table's own script
handles `click`.

A hidden or disabled part receives no events from people or agents: a click,
a change or a row click on one is refused before any script runs.

`save r` sends `beforeSave` along the path of `r`'s background, stores `r`,
then sends `afterSave`. While those two handlers run, `the current record` is
`r`, whatever is on screen, so a background's rules apply to its records
however they are saved: from its own cards, from another background's
record, or from a standalone card. `beforeSave` can `throw` to stop the save,
or change the record, and its changes are stored. Changes made in `afterSave`
are not, unless it saves again.

## 8. Loops

- `repeat for each x in xs` iterates over a snapshot, so the body may change
  `xs`. Iterating `empty` runs zero times; anything other than a list is an error.
- `repeat n times` needs a whole number ≥ 0.

## 9. Errors

- Runtime errors and `throw` can be caught with `try … catch err`. `err` is a
  record: `{message, line}`, plus `value` when the thrown value was not text.
- Errors from the host (a failed save, an HTTP error, an unsupported operation)
  are ordinary catchable errors.
- **Limits cannot be caught (decision):** exceeding the step limit (statements
  plus loop iterations per event; default 1,000,000) or the call depth limit
  (default 100) stops the script even inside `try`, as does cancellation.

## 10. Built-in functions and the standard library

These are called by bare name: `length(x)`, `text(x)`, `number(text)`,
`round(n[, places])`, `abs(n)`, `min(a, b, …)`, `max(a, b, …)`,
`keys(record)`, `append(list, value)`. `append` changes the list in place and
returns nothing. `min` and `max` take numbers, or one list of them
(`max([3, 9, 4])` is 9); empty is not a number, and an empty list is an error.
A stack's own function with one of these names is called instead.

The standard library (`internal/patter/stdlib`) is a set of modules, called
as `module.function(…)`. Their functions take positional arguments, except
`email.send`, which takes named ones. Wherever text is expected, `empty`
counts as `""`. A wrong argument is a catchable error naming the function,
e.g. `text.upper: the argument must be text, got number`.

**text.** Case-sensitive, like `is`.

| Function | Result |
|---|---|
| `text.upper(s)`, `text.lower(s)`, `text.trim(s)` | `s` in capitals, in lower case, or without surrounding spaces |
| `text.split(s, separator)` | A list of the pieces. An empty separator splits into characters; empty text gives `[]`. |
| `text.join(list, separator)` | The elements as text, as `&` would write them, joined |
| `text.replace(s, old, new)` | `s` with every `old` replaced. `old` must not be empty. |
| `text.startsWith(s, prefix)`, `text.endsWith(s, suffix)` | `true` or `false` |

**date.** A calendar day (from `the date` or `date.parse("2026-11-28")`)
stays a calendar day.

| Function | Result |
|---|---|
| `date.addDays(d, n)` | `n` days later, or earlier if `n` is negative |
| `date.addMonths(d, n)` | `n` months later, clamped to the month's last day: Jan 31 plus one month is Feb 28 |
| `date.daysBetween(a, b)` | Calendar days from `a` to `b`, positive if `b` is later. Times of day are ignored. |
| `date.format(d, pattern)` | `d` written with the codes `YYYY` `YY` `MMMM` (November) `MMM` (Nov) `MM` `M` `DD` `D` `dddd` (Saturday) `ddd` (Sat) `HH` (24-hour) `mm` (minutes) `ss`. Other characters, and text in `[brackets]`, are copied as they are. |
| `date.parse(s)` | A date from `YYYY-MM-DD` (a calendar day) or an RFC 3339 time. Anything else is an error. |

**format.** Numbers as text for people: `,` between thousands and `.`
before decimals, with halves rounded away from zero as `round` does.

| Function | Result |
|---|---|
| `format.number(n[, places])` | `format.number(1234.5, 2)` is `"1,234.50"`. Without `places`, the number's own decimals are kept. |
| `format.money(n, currency[, places])` | `format.money(-1234.5, "USD")` is `"-$1,234.50"`. The currency is an ISO 4217 code. Common ones get their symbol (USD, EUR, GBP, ZAR, AUD, CAD, NZD, INR, JPY, KRW); others are written as a code: `"CHF 12.00"`. It rounds to the currency's usual places (none for JPY and KRW) unless `places` says otherwise: `format.money(34019, "USD", 0)` is `"$34,019"`. |
| `format.percent(n[, places])` | `format.percent(0.25)` is `"25%"` |

**random.** Chance, for games and sampling; not for secrets.

| Function | Result |
|---|---|
| `random.number(min, max)` | A whole number from `min` to `max`, both included: `random.number(1, 6)` rolls a die |
| `random.pick(list)` | One element of the list; an empty list is an error |
| `random.shuffle(list)` | A new list with the same elements in random order; the list given is unchanged |
| `random.chance(p)` | `true` with probability `p`, from 0 (never) to 1 (always) |

**email.** `email.send(to:, subject:, body:)` sends a plain-text email and
returns nothing. `to` takes an address or a list of them, and so does the
optional `cc`. The optional `replyTo` takes one address. An address may
include a name: `"Ada <ada@example.com>"`. Line breaks in the subject become
spaces. The sender is set by the workspace, not the script. Without an
`email:` section in `elmsley.yaml`, messages are logged instead of sent.
A refused or failed delivery is a catchable error.

Instead of `subject:` and `body:`, `template:` names one of the stack's email
templates (`emails/<name>.yaml`, see `docs/stack-format.md` §5a), and `data:`
gives the record its `{{field}}` placeholders are filled from:
`email.send(to: loan.borrowerEmail, template: "loan-overdue", data: {loan: loan, late: "3 days"})`.
Giving both a template and a subject or body is an error, as is a
placeholder `data` lacks. The checker reports a template name (written as a
string) that the stack doesn't have, with a suggestion.

## 11. Asking the AI

`ask ai prompt with data as type` sends the prompt and, as JSON, the data to
the server's AI model. With `as`, the answer is constrained to the type by the
API's structured outputs and checked again by the interpreter; dates are sent
as `YYYY-MM-DD` text and come back as dates. A type that allows records of
unknown shape (`record`, `any`, or one containing them) is requested as JSON
text and parsed. Without `as`, the answer is text. If the server has no AI
model, or the model declines, `ask ai` raises a catchable error.

## 12. Query conditions

In a `query … where` condition, an empty column value behaves like SQL `NULL`,
so the in-memory store and a real database agree: arithmetic or negation
involving it is `empty`, and `<`, `>`, `<=` and `>=` with it are false. Use
`is empty` to find such records. Only `and`, `or`, `not`, comparisons,
`contains`, `is in`, `+ - * /`, `&` and unary `-` may involve columns;
parts of the condition that do not mention a column are ordinary Patter.

This differs from the rest of Patter on purpose: outside a query, `empty + 1`
and `empty < 1` are errors. A database cannot raise an error halfway through
a row, so query conditions follow SQL instead, and both stores agree.

## 13. Static checks

`elmsley check` (package `internal/patter/check`) reports problems before a
script runs. Inside a stack each script is checked in its own context: the
parts on its card and background, its message path, and the schema of its
current record.

**Errors**

- a variable read before any assignment to it earlier in the handler (source
  order; an assignment in either branch of an `if` counts)
- an unknown function; too many arguments, or unknown or repeated named
  arguments, for a user-defined function
- an unknown module function, e.g. `email.post`
- a part, card or background reference that matches nothing; the part kind
  matters, so `button "Amount"` does not find `field "Amount"`. A computed name
  (`button named x`) is checked only when it is a constant string, and must not
  be a list, record, boolean or date
- `query` or `new record in` naming an unknown or unbound background
- an `order by` column the background does not have
- a `where` identifier that is both a column and a variable (§5.6 of the
  grammar)
- `sql` with a non-postgres source, `request` with a non-rest source, or an
  unknown source
- `the current record` in a script that has none (a card, or an unbound
  background)
- a field the record does not have, wherever the record's background is known
  (see below)
- a text, number or boolean literal assigned to a field of another type
- an `if` or `repeat while` condition, or an `and`, `or` or `not` operand, that
  is known not to be true or false, e.g. `if count then` when `count` is a
  number (§4)

**Warnings**

- a bound record whose fields are set but which is never saved in the same
  handler. Passing the record to a function, `send`, `return` or another
  variable counts as handing it on and silences the warning. In `beforeSave`,
  changes to `the current record` (or a variable set from it) are not
  reported, since the save in progress stores them.
- `is` or `is not` between values of different kinds, e.g. `"1" is 1`, which is
  always false (or always true for `is not`) since `is` never converts (§3).
  Values that may be empty, such as fields and parameters, are not reported
  against `""`, `[]` or `{}`, which equal `empty`.
- using the result of a call that returns nothing: `append`, or a function
  with no `return` that has a value.

**Record types.** The checker knows a value's background when it comes from
`the current record`, `new record in "…"`, `query "…"`, an index into a query
result, a loop over one, or a variable assigned only from such values. A
variable assigned values of different kinds is not checked.

**Value kinds.** For the condition and `is` checks, the checker also tracks
whether a value is a number, text, boolean, date, list or record: from
literals, operators (`+` gives a number, `&` text, comparisons a boolean),
`the date`, `the time`, `length`, `round`, `text`, `keys`, `query`, record
fields of a known background, annotated parameters, and variables whose
assignments all agree. Anything else, such as a part's value or a loop
variable, is unknown and not checked.

**Mistakes come with suggestions** where a close match exists:
`refund-request has no field "stauts"; did you mean status?`
