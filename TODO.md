# TODO

**Open work is tracked in [GitHub Issues](https://github.com/richardwooding/elmsley/issues).**
This file records what each milestone delivered (DESIGN.md §8), with links to
the issues for what remains.

## Design

- [x] Resolve open questions in DESIGN.md §9
- [x] Write a formal Patter grammar (EBNF) — docs/patter-grammar.md
- [x] Review grammar decisions in docs/patter-grammar.md §8
- [x] One-page Patter spec suitable for LLM prompts (`internal/ai/prompt/patter.md`)
- Claim the names: domains, GitHub orgs, trademark search — [#5](https://github.com/richardwooding/elmsley/issues/5)

## M0 — Patter core

- [x] Lexer (`internal/patter/lexer`)
- [x] AST and parser (`internal/patter/ast`, `internal/patter/parser`)
- [x] Parser: cap syntax tree depth (256) so pathological input cannot recurse without bound
- [x] Formatter (`elmsley fmt`, `internal/patter/format`)
- [x] Interpreter for expressions, statements and handlers (`internal/patter/interp`)
- [x] `elmsley run file.pat` for quick testing (`internal/cli`, `internal/console`)
- [x] Review runtime decisions and static checks — [#6](https://github.com/richardwooding/elmsley/issues/6)

## M1 — Stacks on disk

- [x] Stack format spec (docs/stack-format.md) and `internal/stack`: load, validate, save
- [x] Example stack (`examples/refunds`)
- [x] Checker (`internal/patter/check`, `internal/stackcheck`): unknown variables,
      functions, parts, backgrounds and record fields; argument counts
- [x] Message chains from the stack (`stack.Chain`: part → card → background → stack)
- [x] `elmsley check path ...`
- [x] `stack.Save`: delete files for removed objects (done with the editor, M4)

## M2 — Web UI, browse mode

- [x] Runtime: sessions, navigation, parts as script objects, staged record editing (`internal/runtime`)
- [x] In-memory store from `seed/` data, SQL-like query conditions
- [x] WebSocket server and protocol (`internal/server`), `elmsley serve`
- [x] TypeScript client built with esbuild's Go API (`web/`), light and dark themes, deep links
- [x] Clickable table rows — [#19](https://github.com/richardwooding/elmsley/issues/19)
- [x] Chart and embed parts — [#3](https://github.com/richardwooding/elmsley/issues/3)
- [x] Browser end-to-end tests — [#1](https://github.com/richardwooding/elmsley/issues/1)
- [x] Accessibility review — [#7](https://github.com/richardwooding/elmsley/issues/7)

## M3 — Data

- [x] Workspace file (`elmsley.yaml`, `internal/workspace`) with `${ENV}` secrets
- [x] Postgres store and `sql` (`internal/data/postgres`), query conditions as parameterised SQL;
      equivalence test against the in-memory store
- [x] REST `request` and REST-backed backgrounds (`internal/data/rest`)
- [x] `elmsley serve --data seed|live|auto --workspace …`
- [x] Live end-to-end test of the refunds example (Postgres + fake payments API)
- [x] Check backgrounds against their Postgres tables — [#2](https://github.com/richardwooding/elmsley/issues/2)
- Encrypted secret store — [#8](https://github.com/richardwooding/elmsley/issues/8)
- [x] Environments — [#9](https://github.com/richardwooding/elmsley/issues/9)
- [x] REST pagination and server-side filtering — [#10](https://github.com/richardwooding/elmsley/issues/10)
- [x] Standard library: `text`, `date`, `format`, and `email` over SMTP — [#11](https://github.com/richardwooding/elmsley/issues/11)

## M4 — Edit mode

- [x] Structured edit operations (`internal/edit`), validated, saved to disk, live reload
- [x] Single-editor lock; every tab refreshes after an edit
- [x] Grid editing: drag to move and resize, keyboard nudging, column guides
- [x] Inspector: part settings, add parts, cards, scripts; problems list
- [x] Script editor with the checker's findings, jump to line
- [x] Undo and redo — [#4](https://github.com/richardwooding/elmsley/issues/4)
- [x] Edit background schemas and data sources — [#12](https://github.com/richardwooding/elmsley/issues/12)
- [x] Saving rewrites hand-written files (seed dates, key order, comments) — [#18](https://github.com/richardwooding/elmsley/issues/18)
- [x] Syntax highlighting and inline error markers — [#13](https://github.com/richardwooding/elmsley/issues/13)

## M5 — AI

- [x] Authoring agent (`internal/ai`): tool use over the edit operations on a working copy; reviewed proposals applied atomically
- [x] Script copilot: explain, and fix with an optional instruction (unsaved until reviewed)
- [x] `ask ai … as type` via structured outputs
- [x] Edit-mode AI panel with progress, stop, apply and discard
- [x] Run the live AI test — [#14](https://github.com/richardwooding/elmsley/issues/14)
- [x] Stream long agent turns — [#15](https://github.com/richardwooding/elmsley/issues/15)
- [x] Expose stacks as MCP servers — [#16](https://github.com/richardwooding/elmsley/issues/16)
  - [x] Phase 1: `elmsley mcp` over stdio, read-only tools (`describe_stack`, `list_*`, `get_*`), `mcp: records: read`
  - [x] Phase 2: writes (`records: write`) and button actions (`mcp.actions`) through a session, with `confirm`/`answers`
  - [x] Phase 3: `/mcp` on `serve` over HTTP, with bearer tokens per agent, following edits
  - Edit MCP settings in the editor and AI agent — [#22](https://github.com/richardwooding/elmsley/issues/22)
- [x] AI usage and cost — [#17](https://github.com/richardwooding/elmsley/issues/17)

## Releases

- [x] GoReleaser: binaries, ko image on ghcr.io, Homebrew cask in richardwooding/homebrew-tap (v0.1.0)
