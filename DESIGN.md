# Elmsley — Design

Elmsley is a HyperCard-inspired builder for internal tools. Developers (and an AI
agent working alongside them) assemble **stacks** of **cards**, bind them to data,
and script behaviour in **Patter**, Elmsley's own English-like language.

Status: pre-code design draft. Decisions below were settled in discussion and are
the baseline; §9 records the resolved design questions.

## 1. Goals and non-goals

**Goals**

- Build a working CRUD/admin/approval tool against an existing Postgres database or
  REST API in minutes, not days.
- AI-first authoring: describe the tool, get a stack, review it as a diff.
- Scripts that are easy to read and review, because most of them will be written by
  the AI and checked by a human.
- Self-hosted single Go binary. Stacks are plain text and live in git.
- Contemporary, clean UI. No retro 1-bit aesthetic.

**Non-goals**

- Importing original HyperCard stacks.
- A paint layer / drawing tools.
- Public-facing, high-traffic apps. Elmsley targets internal users.
- Pixel-perfect design tooling. Layout is good-by-default, not Figma.

## 2. Core concepts

| HyperCard | Elmsley | Notes |
|---|---|---|
| Stack | **Stack** | A directory on disk; one tool or a related set of tools. |
| Background | **Background** | Shared layout **plus schema**. May be bound to a data source. |
| Card | **Card** | One instance of a background. For bound backgrounds, a card *is* a record. |
| Button / Field | **Parts** | Button, field, table, chart, image, embed, etc. |
| HyperTalk | **Patter** | See §4. |
| Home stack | **Workspace** | Server-level: data sources, secrets, users, installed stacks. |
| XCMDs | **Extensions** | Later: WASM plugins. |

### 2.1 Backgrounds are schemas, cards are records

The central idea. A background declares fields and binds them to a data source:

- Bound background → `customers` table. Each row is a card. Navigation
  (next/previous/first/last), search (`find`), create, edit and delete are built in.
- Unbound background → a template for standalone cards (dashboards, forms, landing
  cards). Standalone cards are stored in the stack itself.

Simple CRUD tools therefore need zero script. Scripts handle everything else.

### 2.2 Message passing

Events flow up the hierarchy until handled:

```
part → card → background → stack → workspace
```

Any level may handle a message, and may `pass` it on. System messages include
`click`, `change`, `openCard`, `closeCard`, `openStack`, `beforeSave`, `afterSave`,
`idle` (debounced), and `error`. Users can `send` custom messages.

### 2.3 Modes

Replaces HyperCard's user levels:

- **Browse** — use the tool. What end users see.
- **Edit** — move/resize parts, inspector, script editor, AI panel.
- Role-based permissions (§7) decide who may enter Edit mode.

## 3. Architecture

```
┌──────────────────────── elmsley (single Go binary) ────────────────────────┐
│                                                                            │
│  HTTP/WebSocket server ── serves web UI (embedded), JSON API, LSP, MCP     │
│        │                                                                   │
│  Stack runtime ── message dispatch, sessions, card navigation              │
│        │                                                                   │
│  Patter: lexer → parser → AST → checker → interpreter                      │
│        │                                                                   │
│  Data layer ── Postgres, REST (day one); connection pooling, secrets       │
│        │                                                                   │
│  AI layer ── authoring agent, copilot, `ask ai`, structured edit ops       │
│        │                                                                   │
│  Store ── stacks on disk (YAML + .pat), workspace DB (SQLite)              │
└────────────────────────────────────────────────────────────────────────────┘
          ▲
          │ WebSocket (render state down, events up)
┌─────────┴──────────┐
│ Web UI (plain TS)  │  browse renderer, editor, inspector, script editor
└────────────────────┘
```

### 3.1 Where scripts run

**Server-side.** The browser sends events; the server runs Patter, talks to data
sources, and pushes updated card state back. Rationale:

- Credentials never reach the browser.
- One interpreter, one implementation, one place to audit.
- Trivial to expose the same stack over MCP/API.

Cost: a round-trip per event. Acceptable for internal tools. For the MVP **all**
behaviour, including purely visual changes (show/hide, enable/disable), goes through
the server; the client only renders state patches. Hover/focus styling is CSS.
Revisit with declarative client-side rules only if measured latency demands it.

### 3.2 Proposed package layout

```
cmd/elmsley/          CLI: serve, new, check, fmt, lsp
internal/patter/
  token/ lexer/ parser/ ast/ check/ interp/ stdlib/
internal/stack/       stack model, load/save, validation
internal/runtime/     sessions, message dispatch, card state
internal/data/
  postgres/ rest/     data source drivers behind a common interface
internal/ai/          agent, edit-ops, prompt assets (Patter spec)
internal/server/      HTTP, WebSocket, JSON API
internal/lsp/         Patter language server
internal/mcp/         expose stacks as MCP servers
internal/workspace/   users, roles, secrets, audit log (SQLite)
web/                  TypeScript UI, built and embedded via go:embed
```

`patter/` should be importable on its own (moved out of `internal/` once stable) so
it can be tested and fuzzed independently of the rest.

## 4. Patter

### 4.1 Design principles

1. **Readable first.** Reads close to English; reviewing a handler should feel like
   reading a checklist.
2. **One way to say it.** No synonyms, no optional noise words. Small grammar.
3. **Fits in a prompt.** The full spec plus examples must fit comfortably in an LLM
   context, so generation is reliable.
4. **Statically checked.** Unknown parts, fields, records, and type mismatches are
   errors before the script runs. AI output must pass the checker to be accepted.
5. **Data and async are built in.** Queries, HTTP, JSON, and records are core
   syntax. I/O is implicitly awaited; no promises, no callbacks.

### 4.2 Taste

```patter
on click
  set customer to the current record
  if customer.status is "overdue" then
    email.send(to: customer.email, template: "reminder", data: customer)
    set customer.lastReminded to the time
    save customer
    notify "Reminder sent to " & customer.name
  end if
end click

on openCard
  set orders to query "orders" where customerId is the current record.id
  set table "Recent Orders" to orders
end openCard
```

### 4.3 Language overview

The normative grammar is [docs/patter-grammar.md](docs/patter-grammar.md) and the
runtime semantics are in [docs/patter-semantics.md](docs/patter-semantics.md); this
section is an overview.

**Handlers and functions**

```patter
on <message> [param, ...]      -- message handler
  ...
end <message>

function <name> [param, ...]   -- returns a value
  return <expr>
end <name>
```

**Statements**

| Statement | Meaning |
|---|---|
| `set <target> to <expr>` | The only assignment. Target is a variable, a part (`field "Total"`), a part property (`button "Refund".visible`), or a record field (`customer.status`). |
| `if … then … else … end if` | Conditional. |
| `repeat for each x in <list> … end repeat` | Iteration. `repeat while`, `repeat <n> times` also. |
| `send <message> [to <object>]` | Dispatch a message. |
| `pass` | Forward the current message up the hierarchy. |
| `go to card <ref>` / `go next` | Navigation. |
| `save <record>` / `delete <record>` | Persistence (create with the expression `new record in "<bg>"`). Field changes are staged in memory; only `save` writes (one statement, after `beforeSave`, one audit entry). Unsaved changes are discarded when the handler ends, with a checker warning if a modified record is never saved. |
| `notify "<text>"` | UI feedback. (`ask` and `confirm` are expressions.) |
| `try … catch err … end try` / `throw <expr>` | Error handling. |
| `email.send(to: …, template: …)` | Standard-library operations are namespaced calls with named arguments. |

**Expressions**

- Literals: numbers, `"strings"`, `true`/`false`, `empty`, lists `[1, 2]`,
  records `{name: "Ada"}`.
- Property access with `.`: `customer.email`. Parts by name:
  `field "Email"`, `button "Approve"`, `table "Orders"`.
- Built-ins always take `the`: `the current record`, `the current card`,
  `the user`, `the date`, `the time`. `the` is required and only valid before a
  built-in, so built-ins can never collide with user variables.
- Operators: `+ - * / mod`, `&` (concatenate), `is`, `is not`, `<`, `>`, `<=`,
  `>=`, `and`, `or`, `not`, `contains`, `is in`, `is a <type>`. There is no `=`.
- Lists index from 0: `xs[0]`.
- Comments: `-- to end of line`.

**Data**

```patter
set rows to query "orders" where status is "open" order by createdAt desc limit 50
set rows to sql "select * from orders where total > $1" with [1000]
set resp to request get "/items" from "inventory"
set resp to request post "/reserve" from "inventory" with {sku: s, qty: 3}
```

`query` is a small structured DSL over bound sources; `sql` is the escape hatch.
The SQL text must be a string literal (enforced by the grammar), so values can only
enter through `with` parameters. `request` paths are relative to the declared
source's base URL.

**AI**

```patter
set summary to ask ai "Summarise this ticket in one sentence" with the current record
set label to ask ai "Classify as bug, feature, or question" with ticket.body
  as one of ["bug", "feature", "question"]
```

`as one of` / `as <record shape>` constrains output and makes the result typed.

### 4.4 Types

Gradual and mostly inferred: `number`, `text`, `boolean`, `date`, `list of T`,
`record` (shape known when it comes from a bound background or a declared source
schema), `any` (REST responses without a schema). The checker uses background
schemas so `customer.emial` is an error at edit time.

### 4.5 Implementation

- Hand-written lexer and recursive-descent parser with good error recovery and
  spans (essential for the editor and LSP).
- Checker pass producing diagnostics; required to pass before save/activate.
- Tree-walking interpreter first. Bytecode VM only if profiling demands it.
- Execution limits per event: wall time, step count, memory, outbound requests.
- `elmsley fmt` canonical formatter from day one, so AI and human edits diff cleanly.
- Fuzz the parser (`go test -fuzz`).

## 5. Stack file format

The full specification is [docs/stack-format.md](docs/stack-format.md). In
brief, a stack is a directory, designed for readable git diffs:

```
refunds/
  stack.yaml                  name, description, start card, permissions
  stack.pat                   stack-level handlers
  backgrounds/
    refund-request/
      background.yaml         schema, binding, layout, parts
      background.pat
  cards/
    dashboard/
      card.yaml               standalone card: background ref, parts, values
      card.pat
  sources.yaml                data source *references* (no secrets)
```

Example `background.yaml`:

```yaml
name: Refund Request
source: billing-db          # defined in the workspace, not the stack
table: refund_requests
key: id
fields:
  - name: amount
    type: number
    label: Amount
  - name: status
    type: text
    enum: [pending, approved, rejected]
  - name: reason
    type: text
    multiline: true
layout:
  kind: grid                # grid | stack | free
  columns: 12
parts:
  - id: amount
    kind: field
    bind: amount
    col: 1
    span: 4
  - id: approve
    kind: button
    label: Approve
    col: 9
    span: 2
```

Notes:

- Part IDs are stable identifiers; scripts refer to parts by label or ID.
- Layout is responsive grid by default; `free` positioning exists but is secondary.
- Secrets and connection strings live in the workspace, never in the stack.

## 6. AI

AI is core, not a plugin. Three surfaces:

1. **Authoring agent.** Natural-language requests ("build a tool to approve refunds
   from `refund_requests`") become a sequence of **structured edit operations**,
   not raw file writes:
   `addBackground`, `bindSource`, `addPart`, `setProperty`, `writeHandler`,
   `addCard`, … Each op is validated (schema + Patter checker) and the result is
   presented as a reviewable diff the user accepts or rejects.
2. **Copilot in the script editor.** Explain, fix (using checker diagnostics), and
   write handlers for a selected part.
3. **Runtime `ask ai`.** For tools that need LLM steps (summarise, classify, draft).
   Calls are logged in the audit log with token usage.

Also: each stack can be exposed as an **MCP server** (cards/actions as tools), so
external agents can operate internal tools under the same permissions.

Provider: Claude via the Anthropic API by default, behind an interface. The agent
gets introspection tools (list data sources, describe table schema, sample rows
with redaction) so it designs against the real schema.

## 7. Security and operations

- **Auth:** OIDC/SSO; local accounts for dev.
- **Roles:** per workspace and per stack — viewer, user, editor, admin. Actions
  (handlers) can require a role.
- **Secrets:** encrypted in the workspace DB; referenced by name.
- **Audit log:** record changes (who, what, before/after, which stack/handler),
  AI calls, permission changes.
- **Environments:** dev/staging/prod data source mappings per workspace, so the
  same stack runs against different databases.
- **Sandboxing:** Patter has no filesystem or arbitrary network access; outbound
  HTTP only via declared REST sources.
- **Workspace storage:** SQLite by default (zero-config single binary), behind a
  storage interface so Postgres can be added later for HA deployments.
- **Editing:** single-editor lock per stack for the MVP (the AI agent edits under
  the lock of the user driving it); others get read-only. Git covers longer-lived
  collaboration. Real-time co-editing (CRDT) is post-MVP.
- **License:** Apache-2.0.

## 8. MVP plan

Milestones, each demoable:

- **M0 — Patter core.** Lexer, parser, AST, formatter, interpreter for
  expressions/statements/handlers. `elmsley run file.pat` for quick testing.
- **M1 — Stacks on disk.** Load/save the stack format; message dispatch; checker
  aware of backgrounds and parts. `elmsley check`.
- **M2 — Web UI, browse mode.** Go server + TS client over WebSocket; render cards,
  navigation, run handlers server-side.
- **M3 — Data.** Postgres and REST sources; bound backgrounds with built-in CRUD,
  `query`, `sql`, `get/post`.
- **M4 — Edit mode.** Drag/resize parts, inspector, script editor with checker
  diagnostics.
- **M5 — AI authoring.** Structured edit-op API, agent, diff review; copilot in
  script editor; `ask ai`.

Post-MVP: OIDC + roles, audit log, MCP exposure, LSP for external editors,
environments, more data sources, WASM extensions, real-time collaboration.

## 9. Decisions log

| Question | Decision | Why |
|---|---|---|
| `set` vs `put … into` | `set <target> to <expr>` only; no `put` | One way to say it; the checker knows the target type. |
| Is `the` required? | Required, and only valid before built-ins | Built-ins can't collide with variables; reads naturally. |
| When do record changes persist? | Only on `save` | One write, `beforeSave` validation, one audit entry, no half-applied changes. |
| Client-side behaviour | Server round-trip for everything in MVP | One engine; revisit only if latency is measured to be a problem. |
| Concurrent editing | Single-editor lock per stack | CRDTs are expensive; git covers async collaboration. |
| Workspace storage | SQLite, with a storage interface for Postgres later | Zero-config single binary now, HA path later. |
| License | Apache-2.0 | Permissive with patent grant; friendly to company adoption. |
| MCP exposure | Tools generated from the stack (records and listed buttons), off unless `stack.yaml` opts in; stdio (`elmsley mcp`) and HTTP (`/mcp` on serve, a bearer token per agent); agents act through a session like a person and must confirm what a person would | Agents get the same rules and scripts as people; nothing is exposed by accident; spending actions are opted in one by one (#16). |

Further language-level decisions (case sensitivity, no `=`, library calls,
`request`, 0-based indexing, contextual keywords) are recorded in
[docs/patter-grammar.md §8](docs/patter-grammar.md#8-decisions-made-in-this-grammar).

Still open (not blocking M0): whether there will be a hosted offering.
