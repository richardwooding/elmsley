# Patter in one page

Patter is the scripting language of Elmsley, a HyperCard-like builder for
internal tools. It is English-like but strict: one way to say each thing.
Full references: docs/patter-grammar.md, docs/patter-semantics.md.

## Files and handlers

A script holds only handlers and functions. Statements end at the end of a line.

```patter
on click                      -- handles the "click" message
  notify "Hello"
end click

on approve id, reason: text   -- parameters, optionally typed
end approve

function total r: record      -- returns a value
  return r.amount * 1.15
end total
```

`end` must repeat the name. Handlers cannot `return` a value; functions cannot `pass`.

## Statements

```patter
set x to 1 + 2                -- the only assignment; creates x on first use
set field "Total" to x        -- a part's value
set button "Save".visible to false   -- a part property: visible, enabled, label, value, tone
set r.status to "approved"    -- a record field
if a is 1 then … else if b then … else … end if
repeat for each row in rows … end repeat
repeat while n < 10 … end repeat
repeat 3 times … end repeat
exit repeat / next repeat
return value                  -- functions only
send refresh                  -- message to the current card
send refresh with 1, by: x to card "Dashboard"
pass                          -- let the next script on the path handle it
go to card "Dashboard" / go to someRecord / go next | previous | first | last
save r / delete r
notify "text"
try … catch err … end try     -- err.message, err.line
throw "message"
email.send(to: x)             -- library calls: name(args), named args with label:
```

## Expressions

- Literals: `12`, `3.5`, `"text"` (escapes `\n \" \\ \u{1F600}`), `true`, `false`,
  `empty`, lists `[1, 2]`, records `{name: "Ada", "two words": 2}`.
- Operators, loosest first: `or`, `and`, `not`, comparisons, `&` (join as text),
  `+ -`, `* / mod`, unary `-`. Comparisons: `is`, `is not`, `<`, `>`, `<=`, `>=`,
  `contains`, `is in`, `is not in`, `is a number` (type test). There is no `=`.
  Comparisons do not chain.
- Access: `r.field`, `xs[0]` (0-based), `r["key"]`, `f(x)`, `.length` on lists and text.
- Built-ins always take `the`: `the current record`, `the current card`,
  `the current background`, `the current stack`, `the user`, `the date`, `the time`,
  `the target` (the object the message was sent to).
- Parts: `field "Label"`, `button "Label"`, `table "Label"`, `text`, `image`,
  `chart`, `embed`, `audio`, `video` - by label or ID, on the current card or its background. Also
  `card "Name"`, `background "Name"`. A name computed at run time takes `named`:
  `set button named ("cell-" & n).label to "X"`, `go to card named place`. `named` takes one value: a
  variable, or anything else in parentheses (`go to card named (random.pick(names))`); without them
  `card named random.pick(names)` names the card with the module `random`.
- Data:
  - `query "background-id" where status is "open" order by createdAt desc limit 10 offset 0`
    - bare names in `where`/`order by` are the background's fields.
  - `new record in "background-id"`
  - `sql "select … where id = $1" with [x] from "source"` (a postgres or sqlite source; SQL text must
    be a literal; keep to SQL both understand)
  - `request post "/path" from "source" with {…}` (methods get/post/put/patch/delete;
    for get/delete, `with` gives query parameters)
- Dialogs: `ask "Question?"` (text, or empty if cancelled), `confirm "Sure?"` (boolean).
- AI: `ask ai "prompt" with context as one of ["a", "b"]` (types: text, number,
  boolean, date, record, any, `list of T`, `one of [...]`, `{field: type, …}`).
- Long lines: end a line with an operator or `to`, or start the next with
  `and`, `or`, `&`, `+`, `with`, `as`, `from`. Query clauses may start lines.

## Meaning

- No type conversion: `"1" is 1` is false. `&` turns both sides into text.
- `empty` equals `""`, `[]` and `{}`; a missing field is `empty`.
- Conditions must be true or false (`if count > 0`, never `if count`).
- Lists and records are shared, not copied.
- A part in a value position is its value: `set n to field "Amount"` stores the value.
- Record changes stay in memory until `save`. `beforeSave` can `throw` to stop a save,
  or change the record (those changes are stored). In `beforeSave` and `afterSave`,
  `the current record` is the record being saved, even when another is on screen.
- Messages travel part → card → background → stack. Common messages: `click`,
  `change` (a field was edited), `openCard`, `closeCard`, `openStack`,
  `beforeSave`, `afterSave`. Clicking a table row sends the table `click` with
  the row as its argument; rows look clickable only when the table's own script
  handles it: `on click row` / `go to row` / `end click` opens that record.
- Built-in functions: `length(x)`, `text(x)`, `number(text)`, `round(n, places)`,
  `abs(n)`, `min(a, b, …)` and `max(a, b, …)` (or one list), `keys(record)`, `append(list, value)`. `append` changes the list and returns
  nothing: write `append(xs, 1)` on its own line, not `set xs to append(xs, 1)`.
- Library modules (positional arguments; empty counts as ""):
  `text.upper(s)`, `text.lower(s)`, `text.trim(s)`, `text.split(s, sep)`,
  `text.join(list, sep)`, `text.replace(s, old, new)`, `text.startsWith(s, p)`,
  `text.endsWith(s, p)`; `date.addDays(d, n)`, `date.addMonths(d, n)`,
  `date.daysBetween(a, b)`, `date.parse("2026-11-28")`,
  `date.format(d, "D MMM YYYY")` (codes YYYY YY MMMM MMM MM M DD D dddd ddd HH mm
  ss; [text] is literal); `format.number(n, places)` ("1,234.50"),
  `format.money(n, "USD")` ("$1,234.50"; `format.money(n, "USD", 0)` for "$1,235"), `format.percent(0.25)` ("25%");
  `random.number(1, 6)` (both ends included), `random.pick(list)`,
  `random.shuffle(list)` (a new list), `random.chance(0.25)` (true 25% of the time).
- `math.`: `pi() e() sqrt cbrt pow(x, y) exp log(n[, base]) log10 log2 hypot sin cos tan asin acos
  atan atan2(y, x) radians degrees floor(n[, places]) ceil(n[, places]) trunc sign clamp(n, lo, hi)
  gcd lcm factorial binomial(n, k) isPrime`. Angles in radians.
- `stats.`: `count sum mean median mode variance stdev percentile(xs, p)` and `correlation(xs, ys)`, over
  a list of numbers or a field of a list of records: `stats.sum(rows, "amount")`.
- `finance.`: `payment(rate, periods, principal) futureValue(rate, periods, payment[, present])
  presentValue(...) npv(rate, flows) irr(flows) percentChange(old, new) margin(cost, price)
  markup(cost, price) withTax(net, rate) withoutTax(gross, rate) round(n[, places])` (banker's) and
  `allocate(total, parts)` (exact split). Rates are per period (0.05 is 5%); amounts positive.
- `date.` also has `addBusinessDays(d, n[, holidays]) businessDaysBetween(a, b[, holidays])
  isWeekend isBusinessDay startOfMonth endOfMonth`.
- `units.convert(value, "km", "mi")` for length, mass, volume, area, temperature (C F K), time, speed
  and data units; `units.list(kind)`.
- `email.send(to: address or list, subject: text, body: text)`, with optional
  `cc:` and `replyTo:`, sends a plain-text email and returns nothing; the
  sender is set by the workspace. Or `email.send(to: …, template: "name", data: record)`
  sends one of the stack's email templates (emails/<name>.yaml), its `{{field}}`
  placeholders filled from `data`.

## Stacks

A stack has cards and backgrounds. A background bound to a data source
(`source`, `table`/`path`, `key`, `fields`) shows one record per card; its parts
are shared by every record, and `the current record` is the record shown. An
unbound background is a template for standalone cards. Parts sit on a grid
(default 12 columns): `row`, `col`, `span` (width), `height`, all 1-based.
A `field` part may `bind` to a background field. Scripts belong to the stack, a
background, a card, or a part.

Part settings (`props`; an update replaces them all): a `table` may list
`columns`. A `chart` draws its value, a list of records, as one series: `type`
`bar` (default) or `line`, `x` the column across, `y` the numeric column up
(defaults: the first text and first number columns); fill it with
`set chart "Label" to rows`. An `embed` shows a web page: its `url` setting, or
its value if set; http(s) only.
