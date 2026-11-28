# Elmsley

A HyperCard-inspired builder for internal tools, scripted in **Patter**.

Early design stage — see [DESIGN.md](DESIGN.md) and [TODO.md](TODO.md).
The language is specified in [docs/patter-grammar.md](docs/patter-grammar.md)
and [docs/patter-semantics.md](docs/patter-semantics.md).

## Try Patter

Requires Go 1.27+.

```sh
go run ./cmd/elmsley run examples/hello.pat
go run ./cmd/elmsley run examples/fizzbuzz.pat fizzbuzz 15
go run ./cmd/elmsley run examples/invoices.pat total 0.2
```

`elmsley run file.pat [name [args...]]` sends the message `name` (default
`run`) to the script, or calls the function `name` and prints its result.
In the terminal, `notify` prints and `ask`/`confirm` read from stdin; features
that need a stack (parts, records, data sources, AI) report "not supported here".

`elmsley fmt [-l] [-w] [path ...]` formats Patter source in its one canonical
style, like `gofmt`.

`elmsley check path ...` finds mistakes without running anything: unknown
variables, functions, parts, backgrounds and record fields, and more. Paths are
stack directories or single `.pat` files.

```sh
go run ./cmd/elmsley check examples/refunds
```

## Run a stack in the browser

```sh
go run ./cmd/elmsley serve examples/refunds
# Serving Refunds at http://localhost:8080 (seed data in memory)
```

Scripts run on the server; the browser draws cards and sends clicks and edits
over a WebSocket. Without a workspace, bound backgrounds use the records in the
stack's `seed/` folder, held in memory. `--role manager`
sets `the user.role`, which the example's approval rule checks.

The client lives in [web/](web): TypeScript built with esbuild's Go API and
embedded in the binary. After changing `web/src`, run `go generate ./web`;
`cd web && npm install && npm run check` type-checks it (optional, needs Node).

## Edit a stack

Click **Edit** in the top bar (or open `http://localhost:8080/?edit`). Drag
parts to move them, drag the corner to resize, or use the arrow keys (Shift to
resize, Delete to remove). The inspector changes a part's label, kind, field and
visibility, adds parts and cards, and opens scripts; the checker's findings
appear as you go. Every change is saved straight to the stack's files, so it
shows up in `git diff`, and everyone viewing the stack sees it at once. One
person edits at a time. Use `--edit=false` to serve a stack read-only.

## AI

With Anthropic credentials available (`ANTHROPIC_API_KEY`, or `ai.api_key` in
`elmsley.yaml`), edit mode gains **Ask AI**: describe what you want built or
changed, watch the agent work, then review its proposed changes and apply or
discard them; nothing is saved until you apply. The script editor gains
**Explain** and **Fix with AI**, and scripts can use `ask ai "…" with data as
type` for answers constrained to a Patter type. The default model is
`claude-opus-5-5`; set `ai.model` to change it, or `--ai=false` to turn the AI
features off.

## Live data

Stacks name their data sources; an `elmsley.yaml` workspace says how to reach
them, with secrets taken from environment variables. When `elmsley.yaml`
exists, `elmsley serve` uses it (force either way with `--data live|seed`).
Postgres sources store records and run `sql`; REST sources run `request` and
can back a background too. To run the example live, see
[examples/refunds/elmsley.example.yaml](examples/refunds/elmsley.example.yaml).

## Stacks

A stack is a directory of YAML and Patter files; see
[docs/stack-format.md](docs/stack-format.md) and the example in
[examples/refunds](examples/refunds).

## Install

```sh
brew install richardwooding/tap/elmsley          # macOS and Linux
docker run --rm -p 8080:8080 -v "$PWD/my-stack:/stack" \
  ghcr.io/richardwooding/elmsley serve --addr :8080 /stack
```

Binaries for Linux, macOS and Windows are on the
[releases page](https://github.com/richardwooding/elmsley/releases). The
image runs as a non-root user, so the mounted stack must be writable by it for
edits to be saved; add `--edit=false` to serve a stack read-only.

## Releases

Releases are built by [GoReleaser](https://goreleaser.com) (`.goreleaser.yaml`):
pushing a `v*` tag runs `.github/workflows/release.yml`, which tests, then
publishes binaries for Linux, macOS and Windows (amd64 and arm64) with the docs
and examples to a GitHub release, a multi-arch image built with
[ko](https://ko.build) to `ghcr.io/richardwooding/elmsley`, and a cask to
[richardwooding/homebrew-tap](https://github.com/richardwooding/homebrew-tap)
(pushed with a deploy key, secret `HOMEBREW_TAP_DEPLOY_KEY`).

```sh
git tag v0.1.0 && git push origin v0.1.0
HOMEBREW_TAP_DEPLOY_KEY=x goreleaser release --snapshot --clean   # try it locally, into dist/
elmsley version
```
