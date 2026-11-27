# TODO

## Claim the names (do soon)

Checked 2026-11-27 via DNS/GitHub only — not proof of availability, and no
trademark search has been done.

- [ ] Register `elmsley.dev` (no DNS at time of check)
- [ ] Optionally register `elmsley.sh` / `elmsley.io` / `elmsley.app` (also no DNS)
- [ ] Register `patterlang.dev` (and/or `patterlang.org`)
- [ ] Create GitHub org for the project — `elmsley` user is taken; try `elmsley-dev` or `elmsleyhq`
- [ ] Create GitHub org `patter-lang` (was available)
- [ ] USPTO trademark search for "Elmsley" and "Patter" (software classes 9 and 42)
- [ ] Once an org exists, move the repo and update the module path in `go.mod`
      (currently `github.com/richardwooding/elmsley`)

## Design

- [x] Resolve open questions in DESIGN.md §9
- [x] Write a formal Patter grammar (EBNF) — docs/patter-grammar.md
- [x] Review grammar decisions in docs/patter-grammar.md §8
- [x] One-page Patter spec suitable for LLM prompts (`internal/ai/prompt/patter.md`)

## Build

See DESIGN.md §8 for milestones M0–M5.

M0 — Patter core:

- [x] Lexer (`internal/patter/lexer`)
- [x] AST and parser (`internal/patter/ast`, `internal/patter/parser`)
- [x] Parser: cap syntax tree depth (256) so pathological input cannot recurse without bound
- [x] Formatter (`elmsley fmt`, `internal/patter/format`)
- [x] Interpreter for expressions, statements and handlers (`internal/patter/interp`)
- [ ] Review runtime decisions and static checks in docs/patter-semantics.md
- [x] `elmsley run file.pat` for quick testing (`internal/cli`, `internal/console`)

M1 — Stacks on disk:

- [x] Stack format spec (docs/stack-format.md) and `internal/stack`: load, validate, save
- [x] Example stack (`examples/refunds`)
- [x] Checker (`internal/patter/check`, `internal/stackcheck`): unknown variables,
      functions, parts, backgrounds and record fields; argument counts
- [x] Message chains from the stack (`stack.Chain`: part → card → background → stack)
- [x] `elmsley check path ...`
- [ ] `stack.Save`: delete files for removed objects (needed by the editor, M4)

M2 — Web UI, browse mode:

- [x] Runtime: sessions, navigation, parts as script objects, staged record editing (`internal/runtime`)
- [x] In-memory store from `seed/` data, SQL-like query conditions
- [x] WebSocket server and protocol (`internal/server`), `elmsley serve`
- [x] TypeScript client built with esbuild's Go API (`web/`), light and dark themes, deep links
- [ ] Chart and embed parts (placeholders for now)
- [ ] Browser-level end-to-end test (e.g. chromedp) — protocol is covered by Go WebSocket tests
- [ ] Accessibility review of the client (keyboard paths, screen reader labels)

M3 — Data:

- [x] Workspace file (`elmsley.yaml`, `internal/workspace`) with `${ENV}` secrets
- [x] Postgres store and `sql` (`internal/data/postgres`), query conditions as parameterised SQL;
      equivalence test against the in-memory store
- [x] REST `request` and REST-backed backgrounds (`internal/data/rest`)
- [x] `elmsley serve --data seed|live|auto --workspace …`
- [x] Live end-to-end test of the refunds example (Postgres + fake payments API)
- [ ] Encrypted secret store in the workspace DB (DESIGN §7), instead of env only
- [ ] Postgres schema introspection: check a background's fields against its table
- [ ] Environments (dev/staging/prod source mappings)
- [ ] REST: pagination for large collections; server-side filtering where the API supports it
- [ ] `email` and other standard-library modules

M4 — Edit mode:

- [x] Structured edit operations (`internal/edit`), validated, saved to disk, live reload
- [x] Single-editor lock; every tab refreshes after an edit
- [x] Grid editing: drag to move and resize, keyboard nudging, column guides
- [x] Inspector: part settings, add parts, cards, scripts; problems list
- [x] Script editor with the checker's findings, jump to line
- [ ] Browser-level tests of drag, resize and keyboard editing (chromedp) — logic is covered by Go tests, UI only by screenshots
- [ ] Edit background schemas (fields) and data sources
- [ ] Undo (edits are git-friendly; an undo stack in the editor would help)
- [ ] Syntax highlighting and inline error markers in the script editor

M5 — AI:

- [x] Authoring agent (`internal/ai`): tool use over the edit operations on a working copy; reviewed proposals applied atomically
- [x] Script copilot: explain, and fix with an optional instruction (unsaved until reviewed)
- [x] `ask ai … as type` via structured outputs
- [x] Edit-mode AI panel with progress, stop, apply and discard
- [ ] Run the live API test (`ELMSLEY_TEST_LIVE_AI=1`) to confirm the strict tool schemas are accepted — needs credentials
- [ ] Streaming for long agent turns; show the agent's progress text, not just tool steps
- [ ] Expose stacks as MCP servers (DESIGN §6)
- [ ] Usage and cost display per AI request
