# Stack Format

Version 0.1 (draft). Implemented by `internal/stack`. Expands DESIGN.md §5.

A stack is a directory of YAML and Patter files, laid out so that changes
diff cleanly in git and every script is an ordinary `.pat` file that
`elmsley fmt` and `elmsley check` can work on.

Files can be written by hand or by the editor. An edit rewrites only the
files whose content it changes, and within a YAML file only the values that
changed: comments, blank lines, key order, quoting and flow-style lists are
kept. Files the editor creates use block style with two-space indentation.

## 1. Layout

```
refunds/
  stack.yaml                        stack settings and data source references
  stack.pat                         stack script (optional)
  backgrounds/
    refund-request/
      background.yaml               schema, binding, parts
      background.pat                background script (optional)
      parts/
        approve.pat                 script of part "approve" (optional)
  cards/
    dashboard/
      card.yaml                     a standalone card
      card.pat                      card script (optional)
      parts/
        refresh.pat
  seed/
    refund-request.yaml             sample records (optional)
  emails/
    approved.yaml                   an email template (optional)
  assets/
    logo.png                        pictures image parts show (optional)
```

The directory names under `backgrounds/` and `cards/` are the IDs of those
objects. Other files (READMEs, notes) are ignored, but a `.pat` file in a
`parts/` directory must belong to a part.

**IDs** (stack objects and parts) are lower-case kebab-case:
`[a-z][a-z0-9]*(-[a-z0-9]+)*`. They are stable: scripts, `start`, and card
`background` references use them. **Names** and **labels** are free text for
display.

**Field names** are Patter identifiers (`[A-Za-z_][A-Za-z0-9_]*`), because
scripts use them as `record.field`.

## 2. stack.yaml

```yaml
name: Refunds                       # required
description: Approve and track customer refunds.
start: dashboard                    # card or background ID shown first
sources:                            # references only; connections and secrets
  billing-db:                       # live in the workspace, never in the stack
    kind: postgres                  # sqlite | postgres | rest
  payments:
    kind: rest
theme:                              # optional; how the stack looks
  accent: "#2f7d6d"                 # its accent colour; default Elmsley's
  mode: system                      # system (default) | light | dark: the theme people see until they choose
mcp:                                # optional; what agents may use over MCP
  records: write                    # none (default) | read | write
  actions: [approve, reject]        # buttons agents may press
```

**sources.** A `sqlite` source keeps its records in a local SQLite file,
the stack's `.elmsley/data.db` unless the workspace gives a `path`, so it
needs no setup: its tables are made on first use, filled from `seed/`, and
follow the backgrounds' fields. Use it for data the stack keeps itself. A
`postgres` or `rest` source reaches a live system whose connection details
live in the workspace. To move a sqlite stack to Postgres, give each bound
background a `table` (good practice from the start), change the source's
`kind` to `postgres`, create the tables, and add the URL to `elmsley.yaml`;
see [Where records live](data.md).

**theme.** The accent colour fills primary buttons and marks selections, links
and charts. Elmsley derives each theme's shades from it and adjusts them until
button text and accent-coloured text reach 4.5:1 contrast, so any colour stays
readable. `mode` sets the theme a stack opens in; people can still pick their
own in the top bar, which their browser remembers.

**mcp.** Without this section the stack offers nothing over MCP. `elmsley mcp`
then offers:

- with `records: read`, tools to describe the stack and to list and read the
  records of each bound background;
- with `records: write`, also tools to create, update and delete them, which
  save as a person does, so `beforeSave` can refuse a change;
- for each entry in `actions`, a tool that presses that button: on a record of
  its bound background (given by key), on its card, or, for a button on an
  unbound background, on whichever card using that background the agent names
  (`card`) or is on. An entry is a part ID,
  or `owner/part` (a card or background ID, then the part) where the ID alone
  is used in more than one place. A stack with actions also offers
  `open_card`, which goes to a card or record so the agent can look before it
  acts, and `set_field`, which types into a visible, enabled field on the card
  the agent is on and runs its `change` script. A field bound to a record
  changes that record (left unsaved, as a person's typing is), so it needs
  `records: write`. Action results (and creates, updates and deletes) include the
  `screen`: each visible part's label, value and whether it can be used, as a
  person would see them (a table shows its first 25 rows).

The tools are served over stdio by `elmsley mcp`, and over HTTP at `/mcp` by
`elmsley serve` to the agents with tokens in the workspace's `mcp:` section.
Over HTTP they follow edits to the stack as they're made. Agents act as a
user: over stdio the one `elmsley mcp` was started with (`--role`, `--name`,
`--email`), over HTTP their token's. Scripts see them as `the user`, so role
checks apply. An
agent cannot press a button that is hidden or disabled, any more than a person
can. When a script asks for confirmation, the agent must pass `confirm: true`,
and questions from `ask` are answered from the call's `answers`, in order.
Otherwise the dialog is cancelled, as if a person had pressed Cancel: the
script carries on (`confirm` gives false, `ask` gives empty), and the result
lists the dialog under `cancelled`, with a `warning` saying what to send, and
shows where things now stand. Deleting always needs `confirm: true`. An action
on the card or record the agent is already on presses the button there, as a
person would, without opening the card again; only going elsewhere runs
`closeCard` and `openCard`.

In edit mode the card's inspector shows what agents get and sets record
access, and each button's panel has "Agents may press this". The AI authoring
agent can change both when asked. Edits keep `actions` in step: deleting a
listed button (or its card) removes its entry, and a new part that would make
a bare ID ambiguous turns the entry into `owner/part`.

## 3. background.yaml

A background is shared layout plus, optionally, a schema bound to a data
source. On a **bound** background every record is a card, so bound backgrounds
have no card files. An **unbound** background is a template for cards stored
in `cards/`.

```yaml
name: Refund Request                # required
source: billing-db                  # optional; makes the background bound
table: refund_requests              # sqlite and postgres sources: the table (sqlite: optional, default bg_<id>)
path: /refunds                      # rest sources: the collection path
key: id                             # bound backgrounds: the key field
fields:
  - name: id
    type: number                    # text | number | boolean | date
  - name: status
    type: text
    label: Status                   # optional; defaults to the name
    enum: [pending, approved, rejected]   # text only
    required: true
  - name: reason
    type: text
    multiline: true                 # text only
layout:
  columns: 12                       # grid width; default 12
parts:
  - id: amount
    kind: field                     # field | button | table | chart | image | text | embed | audio | video
    label: Amount                   # how scripts usually refer to it
    bind: amount                    # field parts only: a background field
    row: 1                          # grid position, 1-based; required
    col: 1                          # default 1
    span: 4                         # columns wide; default 1
    height: 1                       # rows tall; default 1
    visible: true                   # default true
    enabled: true                   # default true
    props: {}                       # kind-specific settings, below
```

A hidden part (`visible: false`, or set so by a script) is a safe place for
state a person shouldn't see, such as a game's answer: browsers get only its
position, not its label, value or settings, except in the tab that is editing
the stack. Over MCP, `screen` leaves hidden parts out.

Part settings (`props`) by kind; anything else is kept but ignored:

| Kind | Setting | Meaning |
|------|---------|---------|
| table | `columns` | list of the fields to show, in order; default: the first row's fields |
| chart | `type` | `bar` (default) or `line` |
| chart | `x` | the field across the bottom; default: the first text field |
| chart | `y` | the numeric field plotted, default the first number field; or a list of up to 8 fields, each a series in a fixed palette order, with a legend |
| button | `tone` | `default`, `primary` (filled with the accent: the card's main action) or `danger` (filled red: for what can't be undone) |
| embed | `url` | the page to show; must start with `http://` or `https://` |
| image | `src` | `assets/<path>`, a file in the stack's `assets/` directory, or an `https://` address |
| image | `alt` | what the picture shows, for people who can't see it; defaults to the label |
| image | `fit` | `contain` (default: the whole picture, letterboxed) or `cover` (fills the part, cropping) |
| audio | `src` | `assets/<path>` (mp3, m4a, ogg or wav) or an `https://` address |
| video | `src` | `assets/<path>` (mp4 or webm) or an `https://` address |
| video | `poster` | a picture shown before it plays: `assets/<path>` or `https://` |
| video | `captions` | a WebVTT captions file in `assets/` (`.vtt`) |
| text | `style` | `body` (default), `heading` (a larger title with a rule beneath, to start a section of the card) or `note` (small and muted) |
| text | `align` | `left` (default), `center` or `right` |
| text | `tone` | `default`, or `info`, `success`, `warning` or `danger`: a banner with a coloured edge and an icon, so the tone never rests on colour alone |

A text part one row tall lines up with the buttons and fields beside it; a
taller one starts at the top of its area. It shows its value, or its label
while the value is empty.

Rows are at least 52px tall and grow to fit the text in them: a long text
pushes the parts below it down rather than covering them. Give long text (a
list, instructions) a `height` with room for it, about one row for every two
lines at its width, to keep the layout steady. Tables, charts, embeds,
pictures, audio and video never grow a row; they fill the area they are
given.

When browsing, a row that only hidden parts use collapses and the rows below
move up, so hidden parts leave no gap; rows no part uses are kept as spacing.
Edit mode shows the full grid.

On a phone (narrower than 720px) the parts stack, one per line in the order
they are listed, except that a row of two to five buttons stays a row,
filling the width in the same proportions (a key twice as wide stays twice as
wide). If one of three or more buttons has a label longer than eight
characters, they go two to a row instead.

A chart's value is a list of records (`set chart "Sales" to rows`) drawn as
one series in the accent colour, or one per field when `y` lists several, with
a legend, a tooltip naming every series, and a table view of the same values.
Scripts can change a button's or text part's tone: `set button "Delete".tone to
"danger"`. An embed shows its value if
it has one, otherwise its `url`, in a sandboxed frame that cannot reach the
Elmsley page.

### REST collections

A background bound to a rest source lists its records with `GET path`, reads
one with `GET path/<key>`, creates with `POST path`, saves with
`PUT path/<key>` and deletes with `DELETE path/<key>`. By default the list is
one request whose reply is a JSON array. A `rest:` block describes APIs that
wrap or page their results, or that filter:

```yaml
rest:
  items: data                       # dotted path to the array in a reply
  paging: cursor                    # none (default) | link | cursor | page
  cursor: meta.next_cursor          # cursor: where the next cursor is; none ends
  cursor_param: after               # cursor: query parameter for it; default cursor
  # paging: link                    # follow the Link header's rel="next" URL
  # paging: page                    # ?page=1, 2, … until a short or empty page
  # page_param: page                #   default page
  # page_size: 100                  #   sent as page_size_param (default page_size)
  # page_size_param: per_page
  max_pages: 100                    # default 100; a query needing more fails
  filters: [status, customerId]     # fields the API filters by equality
```

Paging follows only links inside the source's URL. When a query's condition
is an `and` of `field is value` terms, the terms on `filters` fields are also
sent as query parameters (`?status=pending`) so the API returns less. The
whole condition, ordering and limits are still applied in memory, so results
match the other stores. A value is sent only when it is a literal or a plain
script value, since it is evaluated twice.

## 4. card.yaml

```yaml
name: Dashboard                     # required
background: summary                 # optional; must be an unbound background
parts: [ … ]                        # card-only parts, same shape as above
values:                             # this card's values for background fields
  title: Daily summary
```

## 5. Seed data

`seed/<background-id>.yaml` holds sample records for a bound background: a
list of maps from field names to values. Until a stack is connected to its
real data sources (M3), `elmsley serve` runs it against an in-memory store
filled from these files, so a stack can be tried with no database. Each record
must include the key, keys must be unique, and values must match field types.

```yaml
- id: 1
  amount: 120
  status: pending
  createdAt: 2026-11-20
```

## 5a. Assets

`assets/` holds the files a stack shows, in subdirectories if you like:
pictures (png, jpg, gif, webp, svg), audio (mp3, m4a, ogg, wav), video (mp4,
webm) and captions (WebVTT `.vtt`). Parts name them by path,
`src: assets/photos/dock.jpg`; a missing file, or one of the wrong kind (a
video's `src` naming a picture), is an error when the stack loads. Audio and
video are served in ranges, so they can be skipped through.

Audio and video parts show the browser's own controls and never play by
themselves; their label names them for screen readers. A video can have a
poster and captions, and the inspector asks for captions when there are none.
A script can set either part's value to an `https:` address or an `assets/`
path, which then plays instead of `src`. `elmsley serve` serves them at `/assets/<path>`, refusing any path that
would leave the directory and any other kind of file; an SVG is served
sandboxed, so scripts inside it never run.

In edit mode, an image, audio or video part's settings pick one of the stack's
files of its kind, upload a new one (pictures up to 5 MB, audio and video up to
25 MB, captions up to 1 MB, of a kind its content must match; it gets a
lower-case name in `assets/`, numbered if taken), or take an `https:` address.
Images also take alt text and fit; videos a poster and captions. Larger files
can be put in `assets/` directly. The card's settings list the files to delete
one, which is refused while a part uses it. Adding and deleting pictures can be
undone like any edit. Other files kept in `assets/` are never touched.

A script can also set an image part's value to an `https:` address, a
`data:image/` URL or an `assets/` path, which then shows instead of `src`. An
image part with nothing to show says so, as does one whose picture fails to
load.

## 5b. Email templates

`emails/<name>.yaml` is an email a script can send by name. Names are
lower-case kebab-case.

```yaml
background: refund-request          # optional: whose records fill it
subject: "Refund for order {{orderId}}"
body: |
  Hi {{customerName}},

  We have refunded {{amount}} for order {{orderId}}.
```

`subject` and `body` are required. Scripts send a template with
`email.send(to: …, template: "approved", data: record)`: each `{{field}}` is
replaced by that field of `data` (`{{customer.email}}` reaches into a record
inside it), written as `&` would write it, with `empty` as nothing. A field
`data` lacks is an error when the email is sent. With `background` set, every
placeholder must name one of its fields, which is checked when the stack
loads; without it, placeholders are checked only when sent (useful when `data`
is a record a script builds). Bodies are plain text. `{{` has no escape.

## 6. Scripts and references

A script reaches parts by `kind "label"` or `kind "id"` (grammar §5.5),
resolved against the parts of the current card and its background. Within one
card plus its background:

- part IDs must be unique;
- a label may not be shared by two parts of the same kind, because
  `button "Save"` would be ambiguous.

The message path for a part's script is part → card → background → stack;
for a record on a bound background it is part → background → stack.

## 7. Validation

Loading a stack checks everything above and reports all problems at once,
each with its file (and line, for YAML syntax and unknown keys):

- email templates without a subject or body, with a malformed placeholder, or
  naming a field their `background` doesn't have

- unknown YAML keys; missing required keys
- invalid IDs, field names, field types, part kinds
- `enum` or `multiline` on non-text fields
- unknown `source`; `table` missing for postgres, `path` missing for rest;
  `key` missing or not a field on bound backgrounds; `table`, `path` or `key`
  on unbound backgrounds
- duplicate field names; duplicate part IDs or same-kind labels in one scope
- `bind` on a non-field part, or to a field the background does not have
- grid placement outside `1 … columns`, or non-positive sizes
- `start` or a card's `background` naming nothing, or a card on a bound
  background
- `mcp.records` other than `none`, `read` or `write`; an `mcp.actions` entry
  that names no part, a part that is not a button, a button on an unbound
  background, an ID used in more than one place, or the same button twice
- card `values` for unknown fields, or of the wrong type
- part scripts with no matching part
- seed files for unknown or unbound backgrounds; seed records with unknown
  fields, wrong types, or missing or repeated keys

Scripts are not parsed by the loader; `elmsley check` does that.

**Live data.** With a workspace, `elmsley check --live` and `elmsley serve`
(on live data) also compare each background bound to a postgres source with its
table: the table must exist, each field must have a column of the same name
(case matters: create camelCase columns quoted) and of a fitting type, and the
key should be a primary key or unique column. `serve` will not start while
there are errors.

| Field type | Column types |
|---|---|
| `number` | `smallint`, `integer`, `bigint`, `numeric`, `real`, `double precision` |
| `text` | `text`, `varchar`, `char`, `name`, enums and other user-defined types such as `citext` |
| `boolean` | `boolean` |
| `date` | `date`, `timestamp`, `timestamptz` |
