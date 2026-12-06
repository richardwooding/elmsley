# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

Elmsley is a HyperCard-inspired builder for internal tools, written in Go, with its own scripting language, **Patter**. `DESIGN.md` is the design; `TODO.md` records what each milestone delivered; open work is tracked in GitHub Issues (reference them in commits, e.g. `Fixes #3`).

## Commands

```sh
go build ./... && go vet ./... && gofmt -l .     # gofmt -l must print nothing
go test ./...                                    # unit tests; no external services needed
go test ./internal/patter/parser -run 'TestExpr/1_\+_2'   # one table case (subtest names are the inputs)
go test -race ./internal/server ./internal/edit ./internal/runtime   # packages with concurrency
```

- **Fuzz tests** exist for the lexer, parser, formatter and checker: `go test ./internal/patter/format -run '^$' -fuzz FuzzSource -fuzztime 60s` (also `FuzzLexer`, `FuzzParseFile`, `FuzzFile`).
- **Postgres integration tests** skip unless `ELMSLEY_TEST_POSTGRES` is set. A Podman container `elmsley-test-pg` serves them:
  `ELMSLEY_TEST_POSTGRES=postgres://postgres:elmsley@127.0.0.1:5437/elmsley go test ./internal/data/...`
  (start it with `podman run -d --name elmsley-test-pg -e POSTGRES_PASSWORD=elmsley -e POSTGRES_DB=elmsley -p 127.0.0.1:5437:5432 postgres:17`).
- **Browser tests** (`internal/e2e`) drive headless Chrome with chromedp v0.23 (generic API: `chromedp.Do`/`Run`, `chromedp.CSS(…)` selectors, `Evaluate[T]`) against an in-process server on a copy of `examples/refunds`; they skip when Chrome is missing. After changing `web/src`, run `go generate ./web` before them, since they use the embedded `web/dist`. `TestAccessibilityAudit` runs axe-core over every screen in both themes when `ELMSLEY_AXE` names an `axe.min.js` (e.g. from `npm install axe-core` outside the repo). Text colours must reach 4.5:1 on every surface; use `--accent-ink`, not `--accent`, for accent-coloured text. `TestScreenshots` writes every example's cards (both themes, and a phone) and a game in progress to `$ELMSLEY_SCREENSHOTS`: look at them after UI changes. CI (`.github/workflows/ci.yml`) runs gofmt, vet and the tests with axe-core 4.11.4 and the screenshots, kept as the run's artifact.
- **Live Claude API test** is opt-in and costs money: `ELMSLEY_TEST_LIVE_AI=1 ANTHROPIC_API_KEY=… go test ./internal/ai -run TestLive -v`. With an `ant auth login` session instead of a key: `env $(ant auth print-credentials --env) ELMSLEY_TEST_LIVE_AI=1 go test ./internal/ai -run TestLive -v`.
- **`-race` builds of packages importing the Anthropic SDK** (`internal/ai`, `internal/server`) take several minutes to compile; give them a long timeout.
- **Web client:** after changing `web/src`, run `go generate ./web` (esbuild via its Go API, no Node needed). `web/dist` is committed and embedded, and `TestDistUpToDate` fails if it is stale. Type-check with `cd web && npm install && npm run check` (TypeScript, strict).

Releases: `.goreleaser.yaml` (GoReleaser v2, pinned to v2.20.3 in `.github/workflows/release.yml`) builds on `v*` tags. It also builds a ko image to `ghcr.io/richardwooding/elmsley` and pushes a cask to `richardwooding/homebrew-tap` over SSH with a deploy key (secret `HOMEBREW_TAP_DEPLOY_KEY`; set any value locally). Check changes with `goreleaser check` and `HOMEBREW_TAP_DEPLOY_KEY=x goreleaser release --snapshot --clean` (output in the ignored `dist/`). Its `go mod tidy` hook must leave the tree clean, so commit `go.mod`/`go.sum` tidied. `elmsley version` reports the `-ldflags` values set in `cmd/elmsley/main.go`, falling back to Go build info.

Running things:

```sh
go run ./cmd/elmsley run examples/hello.pat [name [args...]]   # Patter in the terminal
go run ./cmd/elmsley fmt -l -w <paths>                         # gofmt-style formatter
go run ./cmd/elmsley check examples/refunds                    # static checks for a stack or .pat files
go run ./cmd/elmsley serve --role manager examples/refunds     # http://localhost:8080, ?edit opens edit mode
go run ./cmd/elmsley mcp examples/refunds                      # MCP server on stdio (stack.yaml's mcp: section)
go run ./cmd/elmsley export --players dist/players examples/calculator   # a desktop app (docs/native-apps.md)
```

**Desktop apps** (`docs/native-apps.md`): `cmd/elmsley-player` is a Wails v3 window onto a stack served in-process by `internal/player`; it is behind the `player` build tag (`go build -tags player,production`), so `./...` skips it and needs no GTK. `internal/bundle` packs a stack (only `stack.OwnedRoots`, never `elmsley.yaml`), joins it to a player (a trailer on Windows/Linux, `Contents/Resources/stack.zip` in the macOS bundle) and fetches players from the release (`Players`, checksummed, cached). Records persist in `runtime.FileStore`. Build players with `cmd/elmsley-player/build.sh <platform>`; the release workflow's `players` jobs build all five and upload them with their own checksums. The editor's Export as app is the `exportApp` message, answered by a one-time `/export/{token}` download (edit lock required; `server.Options.Players`).

`serve` and `mcp` share `openStack` (`internal/cli/open.go`) for loading, checking and connecting data, and `mailer` for email (SMTP from the workspace, else logged to stderr). `serve` uses live sources if `elmsley.yaml` exists (otherwise the stack's local data, `.elmsley/data.db`, seeded from `seed/`; `docs/data.md`), saves edits straight into the stack directory, and enables AI unless `--ai=false`. Flags: `--data seed|memory|live|auto`, `--reset-data`, `--workspace`, `--env` (an `environments:` entry in `elmsley.yaml` that replaces sources by name; default `$ELMSLEY_ENV`), `--edit`.

## Architecture

**Patter pipeline** (`internal/patter/`): `token` → `lexer` → `parser` → `ast` → `check` / `interp` / `format`.
- `docs/patter-grammar.md` is normative for the lexer and parser, whose functions mirror its productions. `docs/patter-semantics.md` records runtime and checker behaviour. Change the docs with the code. The AI's compact language reference, `internal/ai/prompt/patter.md`, must be kept in step too.
- **Line breaks** are statement terminators, except after trailing or before leading continuation tokens (lexer). Query clauses on new lines are rejoined by the parser.
- **Parser error recovery:** at most one error per line, then skip to the end of the statement. Syntax-tree depth is capped at 256 (`maxDepth`).
- **`ast.SExpr`** renders trees compactly; tests compare against it.
- **`interp`** is a tree-walker. Everything with side effects goes through `interp.Host` (`BaseHost` returns `ErrUnsupported`). Step and depth limits raise `LimitError`, which scripts cannot catch.
- **`check`** works from an `Env`; any nil field means "unknown, don't check", so the same checker serves lone files and stack scripts. `internal/stackcheck` builds each script's `Env`: its parts, current-record schema, and functions along its message path.
- **`format`** re-parses its output and refuses it if the `SExpr` differs.

**Stacks** (`internal/stack`, spec in `docs/stack-format.md`): directories of YAML and `.pat` files.
- Loading is strict: unknown YAML keys are errors. Validation runs only once every file decodes.
- `Save` writes only files whose content changed and removes only files the format owns. A changed YAML file is merged into its existing `yaml.Node` tree (`merge` in `save.go`: keys keep their order, list items match by `id`/`name`, equal scalars keep their spelling), then its blank lines are restored, so hand-written comments and style survive edits.
- `Stack.Chain` gives the message path: part → card → background → stack.

**Runtime** (`internal/runtime`):
- `Runtime.Reload` publishes immutable versions (stack plus parsed scripts) through an `atomic.Pointer`. Each `Session` moves to the latest version at the start of its next event, re-finding its card or record by ID, while running scripts finish on their own version.
- `Session` is the `interp.Host`.
- Records carry `Origin` (the `*stack.Background`). Always resolve it by ID through `originBackground`, since pointers go stale after a reload.
- Record edits are staged on a copy until `save`.
- Records come from a `Store`: `internal/data/sqlite` (local data: a stack's `.elmsley/data.db`, a desktop app's `data.db`; tables made and seeded per bound background, following field additions), `MemStore` (`--data memory`, tests, the renderer), `internal/data/postgres`, or `internal/data/rest`, routed by `internal/data.Connections`. `sql`/`request` go through `Sources`, and `ask ai` through `AI`.

**Query semantics must match across stores.** `runtime.FilterRecords` (in memory) and the SQL `where` compiler (`internal/data/sqlwhere`, with a Postgres and a SQLite `Dialect`) must agree: empty values behave like SQL NULL in arithmetic, and comparisons are two-valued (hence `COALESCE(…, false)`). `storetest.Conformance` enforces this: always for SQLite, against a real database for Postgres. CLI tests that serve the repo's examples pass `--data memory`, so they never write `.elmsley/` into `examples/`.

**Editing** (`internal/edit`):
- Every change is an `edit.Op` (`addBackground`/`deleteBackground`/`setSeed` build records models: the AI's way to a background with fields and sample records rather than `sql "create table"`), applied to a fresh `stack.Load` copy, validated, saved, then `rt.Reload`. A refused op writes nothing.
- `Editor` holds the single-editor lock. `ApplyAll` is atomic.
- **Undo/redo** keep the bytes of the files the format owns before and after each edit (not `Stack` values, which would lose formatting). Undo restores them only if the files are still exactly as the edit left them; history belongs to the session holding the lock.
- The browser editor and the AI agent both use these ops. Schema ops (`schema.go`: fields, bindings, sources) change only the stack; a field rename carries over to bound parts, the key, REST filters, seed records and card values, and a type change converts sample values or drops them. `setMCP` and `setAction` edit `stack.yaml`'s `mcp:` section; `Apply` keeps `mcp.actions` following their buttons through every other op (`followActions`: entries for deleted buttons go, bare IDs made ambiguous become `owner/part`).

**Server** (`internal/server`): one WebSocket and one `Session` per tab. The JSON protocol is documented in the package doc comment.
- A reader goroutine routes dialog answers and `aiCancel` directly. A processing goroutine handles events one at a time and sends a fresh view after each, so a script can block on `ask`/`confirm` while its answer is read.
- Edits trigger `refreshOthers`.
- The address names where a tab is (`#card`, or `#background/key` for a record, via `go` with `key`), so links are shareable and a reconnecting tab returns to the same record. While disconnected the client makes the card and inspector `inert` under a banner. `Server.CloseSessions` closes every WebSocket (serve calls it before `Shutdown`, which leaves hijacked connections open).
- Cross-origin WebSocket connections are refused. Every response carries a strict Content-Security-Policy (`contentPolicy`: no inline script or style, so client code may change styles only through the DOM), `nosniff` and `no-referrer`. `GET /assets/{path...}` serves the stack's `assets/` files (`stack.OpenAsset`, confined by `os.Root`; only `stack.AssetTypes`, which `stack.AssetKind` sorts into image, audio, video and captions; ranges for media; SVG under `svgPolicy`, a sandbox). Pictures are edited by `addAsset` (base64 upload, `edit.MaxAssetSize`, content must match the extension) and `deleteAsset`; `Stack.AssetData` carries new bytes to `stack.Save`, which also removes served-type files the stack no longer lists (only for a stack loaded with assets). `assets/` is in the editor's `ownedRoots`, so undo covers uploads; `readFile` caches contents so snapshots share them. The editing WebSocket's read limit is raised for uploads.

**Web client** (`web/src`): plain TypeScript.
- `render.ts` updates parts in place by ID, so typing never loses focus.
- `editor.ts` is edit mode: grid drag and resize, the inspector, the script editor, and the AI panel.

**AI** (`internal/ai`): `anthropic-sdk-go/v2` (pinned v2.9.0), beta Messages API with server-side refusal fallbacks, default model `claude-opus-5-5`.
- **Authoring agent:** a manual tool-use loop over a `workingCopy`. With `Config.Renderer` (serve passes `internal/render`, headless Chrome via chromedp, offered only when Chrome starts) it also has `look_at_card`, whose tool result is a picture of the working copy's card (desktop or phone), so it can see and fix its layouts. With `Config.Web` (workspace `ai.web`, default on) it also has the `web_search_20260209`/`web_fetch_20260209` server tools (a `pause_turn` resumes the loop; searches are priced in `Usage`), and `Config.MCPServers` (workspace `ai.mcp_servers`): remote ones through the API's MCP connector (`mcp_servers` + `mcp_toolset`, beta `mcp-client-2025-11-20`), local `command` ones run by Elmsley as an MCP client (`mcplocal.go`, tools named `server__tool`; tests swap `transportFor` for in-memory transports). Only the authoring agent gets these, never `ask ai` (docs/ai.md). `AuthorWithProgress` takes `Progress{Step, Text, Change}`; `Change` runs after each accepted op, and the server (`preview.go`) runs the working copy on sample data at the card the AI is working on and sends the editing tab `aiPreview` (view plus the parts just touched), which the client shows in place of the card until the proposal is applied or discarded (`Editor.previewing`, real views held meanwhile). A refused op is rolled back by reloading from disk and replaying the accepted ops. It returns a `Proposal`; nothing is saved until `Editor.ApplyAll`.
- **`ask ai … as T`:** structured outputs. Types allowing records of unknown shape are requested as JSON text.
- **Request size:** non-streaming requests (`Client.send`: copilot, `ask ai`) must keep `MaxTokens` ≤ 16000, or the SDK refuses them. Agent turns stream (`Client.stream`, 64000 per turn) and forward the model's text as `aiText`. Their tools set `eager_input_streaming`, so the API no longer validates tool inputs; `decodeStrict` does. Strict tool schemas may have at most 24 optional properties between them (`maxStrictOptional`, enforced by `TestStrictToolsOptionalLimit`), so `edit` is not strict.
- **Usage and cost:** every request goes through `Client.send`, which adds its usage to the feature call's `ai.Usage`, priced by the model that served it (fallbacks included) from the list prices in `usage.go`. Update that table when models or prices change.
- **Tests:** a fake HTTP Messages API. Its handler must read the whole request body, or the server never notices the client cancelling. It answers through `aitest.Reply`, which turns a scripted message into SSE events when the request streams.

**Standard library** (`internal/patter/stdlib`, documented in `docs/patter-semantics.md` §10): the `text`, `date`, `format`, `email`, `random`, `math`, `stats`, `finance` and `units` modules (business days are in `date`; `business.go`), passed to the interpreter as `interp.Options.Modules`, with their names given to the checker via `stdlib.Names()`. `email.send` hands a `stdlib.Message` to a `Mailer`: `internal/email.SMTP` when `elmsley.yaml` has an `email:` section, otherwise `email.Log`. The sender address comes from the workspace, never from scripts. `template:` sends one of the stack's `emails/<name>.yaml` templates instead (`stack.Email`; placeholders `{{a.b}}` are parsed and filled by `stack.Fill`, the one parser for validation and sending), with the session's current stack version passed to `stdlib.Modules` as `Templates`. Keep the AI reference's module list in step.

**MCP** (`internal/mcp`, go-sdk v1.8.0, imported as `sdk`): `elmsley mcp` serves one stack over stdio as its `stack.yaml` `mcp:` section allows. Tools are generated from the stack (`describe_stack`, `list_<bg>`, `get_<bg>`; with `records: write` also `create_`/`update_`/`delete_<bg>`; `<owner>_<button>` per `mcp.actions` entry, taking `key` for a bound background's button and an optional `card` for a shared (unbound) background's; IDs with `-` as `_`, and `NewServer` refuses two tools with one name), added with `Server.AddTool` and hand-written schemas, so arguments are decoded strictly by the package itself. Reads go straight to the `Store`; everything else runs in one `runtime.Session` per MCP connection (`act.go`), one call at a time, through the same methods a browser uses (`GoToRecord`, `SetFields`, `SaveRecord`, `Event`). The session's `Client` is a `callClient` rebuilt per call: `confirm` says yes only with `confirm: true`, `ask` answers from `answers`, and otherwise they are cancelled (as a person pressing Cancel, which scripts already handle; an error would be catchable by a script's `try`). The script carries on, so the call succeeds and its result lists the dialogs under `cancelled`, with a `warning` saying what to send. Action tools navigate only when the session is elsewhere, so pressing a second button doesn't re-run `openCard`. `set_field` types into a field on the current screen through `Session.Change` (fields only; a bound field needs `records: write`). `Session.Event`, `Change` and `ClickRow` refuse hidden or disabled parts (`usablePart`), for browsers and agents alike. Over HTTP (`mcp.NewHTTPHandler`, mounted by `server.Options.MCP` as `GET`/`POST`/`DELETE /mcp`, since a method-less pattern would conflict with `GET /`): `http.NewCrossOriginProtection`, then the SDK's `auth.RequireBearerToken` with tokens from the workspace's `mcp:` section, compared in constant time. The token's name is `TokenInfo.UserID`, which the SDK uses to tie each session to its token, and `Options.Users` maps it to `the user`. HTTP servers are `Live`: `Runtime.OnReload` rebuilds the tools after each edit, asynchronously so that notifying clients never holds the edit lock. A connection's session is dropped when `ServerSession.Wait` returns, and idle sessions time out after 30 minutes. List filters become a `query … where` whose values are identifiers that cannot be field names, resolved by the query's `Eval`, so every store treats them as script values. `testdata/schemas.json` fixes the generated schemas (`UPDATE_GOLDEN=1` to refresh). On stdio, stdout carries only the protocol; logs and diagnostics go to stderr. The plan for writes, actions and HTTP is on issue #16.

**Theming:** `docs/design-tokens.md` lists the client's tokens: type (`--fs-*`), spacing on a 4px grid (`--sp-*`) and colours; new CSS uses them rather than raw values. Colours are tokens in `web/src/app.css`; dark ones apply under a dark system unless `data-theme="light"`, or with `data-theme="dark"` (the two copies must match, `TestDarkTokensMatch`). The top bar's picker (`theme.ts`) remembers a choice per browser; otherwise the stack's `theme.mode` applies. A stack's `theme.accent` becomes `--sl-*`/`--sd-*` custom properties on `<html>` (`accent.ts`, which adjusts shades to 4.5:1), since the CSP allows no inline `<style>`.

**Calendar days** (`interp.Date` with `DateOnly`) are held at UTC midnight everywhere (data, `the date`, `date.parse`), because dates compare as instants.

**CLI:** `cmd/elmsley` is a thin wrapper around `internal/cli.Main` (testable). `internal/console` is the terminal `Host` for `elmsley run`.

## Conventions

- **Tests** are table-driven and compare exact strings: output, `file:line:col` positions, error messages.
- **Shared fixtures:**
  - `examples/refunds`, the full example stack with seed data, `schema.sql` and a workspace template
  - `examples/loan-desk`, a larger example (hackathon winner), and `examples/ballast-and-bounty`, a trading game (games hackathon winner). `examples/calculator` is the smallest stack: one card, one script. Every example stack must stay checker-clean, formatted and servable over MCP (`TestExamplesAreClean`, `TestRepoFilesAreFormatted`, `TestExamplesServe`).
  - `internal/patter/testdata/refund.pat`, the grammar §7 example
- **Formatting is enforced:** example `.pat` files must stay canonical (`TestRepoFilesAreFormatted`).
- **User-facing errors** are plain English, positioned as `path:line:col: message`, with "did you mean" suggestions where the checker has candidates.
- **New dependencies** are pinned to a release at least two weeks old.
- **Secrets** live only in `elmsley.yaml` as `${ENV}` references, never in stacks.
- **Commits** use `Richard Wooding <richard.wooding@gmail.com>` (set in this repo's git config).
