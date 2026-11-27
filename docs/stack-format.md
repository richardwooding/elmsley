# Stack Format

Version 0.1 (draft). Implemented by `internal/stack`. Expands DESIGN.md §5.

A stack is a directory of YAML and Patter files, laid out so that changes
diff cleanly in git and every script is an ordinary `.pat` file that
`elmsley fmt` and `elmsley check` can work on.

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
    kind: postgres                  # postgres | rest
  payments:
    kind: rest
```

## 3. background.yaml

A background is shared layout plus, optionally, a schema bound to a data
source. On a **bound** background every record is a card, so bound backgrounds
have no card files. An **unbound** background is a template for cards stored
in `cards/`.

```yaml
name: Refund Request                # required
source: billing-db                  # optional; makes the background bound
table: refund_requests              # postgres sources: the table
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
    kind: field                     # field | button | table | chart | image | text | embed
    label: Amount                   # how scripts usually refer to it
    bind: amount                    # field parts only: a background field
    row: 1                          # grid position, 1-based; required
    col: 1                          # default 1
    span: 4                         # columns wide; default 1
    height: 1                       # rows tall; default 1
    visible: true                   # default true
    enabled: true                   # default true
    props: {}                       # kind-specific settings, e.g. table columns
```

## 4. card.yaml

```yaml
name: Dashboard                     # required
background: summary                 # optional; must be an unbound background
parts: [ … ]                        # card-only parts, same shape as above
values:                             # this card's values for background fields
  title: Daily summary
```

## 5. Scripts and references

A script reaches parts by `kind "label"` or `kind "id"` (grammar §5.5),
resolved against the parts of the current card and its background. Within one
card plus its background:

- part IDs must be unique;
- a label may not be shared by two parts of the same kind, because
  `button "Save"` would be ambiguous.

The message path for a part's script is part → card → background → stack;
for a record on a bound background it is part → background → stack.

## 6. Validation

Loading a stack checks everything above and reports all problems at once,
each with its file (and line, for YAML syntax and unknown keys):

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
- card `values` for unknown fields, or of the wrong type
- part scripts with no matching part

Scripts are not parsed by the loader; `elmsley check` does that.
