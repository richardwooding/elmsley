<img src="docs/images/logo.svg" alt="" width="64">

# Elmsley

A HyperCard-inspired builder for internal tools. Build cards from fields,
buttons and tables, bind them to Postgres or a REST API, and script them in
**Patter**, a small English-like language:

```patter
on click
  set refund to the current record
  if refund.amount > 500 and the user.role is not "manager" then
    notify "Refunds over 500 need a manager"
    return
  end if
  set refund.status to "approved"
  save refund
end click
```

Elmsley is a single Go binary: it serves your tools to the browser, lets you
edit them there (with an AI assistant if you like), and keeps every stack as
plain files you can review in git.

## Install

```sh
brew install richardwooding/tap/elmsley                    # macOS and Linux
go install github.com/richardwooding/elmsley/cmd/elmsley@latest
docker pull ghcr.io/richardwooding/elmsley
```

Binaries for Linux, macOS and Windows are on the
[releases page](https://github.com/richardwooding/elmsley/releases).

## Quick start

The repository includes an example stack for approving refunds:

```sh
git clone https://github.com/richardwooding/elmsley && cd elmsley
elmsley serve --role manager examples/refunds
```

Open http://localhost:8080. The example starts from sample data in its
`seed/` folder and keeps your changes in `.elmsley/data.db` beside it, so
there is nothing else to set up (`--reset-data` starts afresh; see
[Where records live](docs/data.md)). `--role` sets
`the user.role`, which the example's approval rule checks.

For a bigger example, try `elmsley serve examples/loan-desk`: an equipment
loan desk with items and loans, check-out and returns, overdue reminders, and
a dashboard. It won an agent hackathon held to find a livelier example; see
[its README](examples/loan-desk/README.md).

Or play a game: `elmsley serve examples/ballast-and-bounty` is a sky-trading
game, where you captain a cargo airship for a 20-day season among floating
islands, buying low, selling high and dodging squalls and raiders. It won an
agent games hackathon; see [its README](examples/ballast-and-bounty/README.md).
AI agents can play it too, with `elmsley mcp examples/ballast-and-bounty`.

The smallest complete stack is `examples/calculator`: a pocket calculator on
one card, its keys all handled by one short script. Start there to see how a
stack fits together; see [its README](examples/calculator/README.md).

Any stack can become a desktop app for macOS, Windows or Linux: in the
editor choose **Export as app**, or run `elmsley export examples/calculator`.
The app runs offline from the stack's seed data and keeps changes on that
computer; see [Desktop apps](docs/native-apps.md).

With Docker, mount a stack and listen on all interfaces:

```sh
docker run --rm -p 8080:8080 -v "$PWD/examples/refunds:/stack" \
  ghcr.io/richardwooding/elmsley serve --addr :8080 /stack
```

The image runs as a non-root user, so edits are saved only if it can write to
the mounted folder; add `--edit=false` to serve a stack read-only.

## What you can do

**Use tools in the browser.** Scripts run on the server; the browser draws the
cards. Records of a bound background are cards you page through, edit and save.
Press `/` (or ⌘K) to go to a card or a record by its key or any text in it, and
`?` for the keyboard shortcuts. Each record has its own address to share.

**Edit in place.** Click **Edit** (or open `/?edit`) to drag and resize parts,
change them in the inspector, add parts and cards, edit backgrounds' fields
and data bindings, and write scripts with the checker's findings alongside; undo and redo with ⌘Z / ⇧⌘Z (Ctrl+Z / Ctrl+Y). Changes are saved straight to the stack's files
and everyone viewing the stack sees them at once. One person edits at a time;
`--edit=false` turns editing off.

**Ask the AI.** With Anthropic credentials (`ANTHROPIC_API_KEY`, or `ai.api_key`
in `elmsley.yaml`), describe what you want built and review the changes the
assistant proposes before applying them. It can search the web, look at the
cards it lays out, and use MCP servers you configure (see [The AI
assistant](docs/ai.md)). The script editor can explain and fix
scripts, and scripts can call `ask ai "…" as one of ["low", "high"]` for answers
of a given type. Each AI result shows the tokens it used and an estimated cost,
and `serve` logs the same for every call. `--ai=false` turns this off.

**Connect real data.** A stack names its data sources; an `elmsley.yaml`
workspace says how to reach them, with secrets read from the environment. When
the file exists, `elmsley serve` uses it (`--data live|seed` to choose), and
its `environments:` section lets one stack run against staging or production
sources with `--env staging` (or `ELMSLEY_ENV`). Postgres
sources store records and run `sql`; REST sources run `request` and can back a
background, following the API's paging and passing simple filters to it. `elmsley check --live` compares each background with its table, and
`serve` refuses to start on a mismatch. To run the example live, see
[examples/refunds/elmsley.example.yaml](examples/refunds/elmsley.example.yaml).

**Calculate, send email and format values.** Scripts call library modules:
`text`, `date` (with business days) and `format` for working with values;
`math`, `stats`, `finance` and `units` for science and business (square roots
to IRR, means to loan payments, exact money splits and unit conversion); and
`email.send(to:, subject:, body:)`, which sends through any SMTP relay set up
in the `email:` section of `elmsley.yaml`. Emails can also be kept as
templates in the stack (`emails/<name>.yaml`, with `{{field}}` placeholders)
and sent with `email.send(to:, template:, data:)`. Without that section, `serve` logs
the messages instead of sending them.

**Let AI agents use a stack.** `elmsley mcp examples/refunds` serves a stack to
an AI agent over [MCP](https://modelcontextprotocol.io) on stdin and stdout,
with data from the same places as `serve`. A stack opts in from its
`stack.yaml`: `records: read` lets the agent describe the stack and list and
read records, `records: write` lets it create, update and delete them, and
`actions` lists the buttons it may press, such as the example's Approve and
Reject. After each action the agent sees the screen as a person would, and
`open_card` lets it look first; `set_field` types into a field on the card, as a person would. The agent acts as an ordinary user (`--role`, default `user`), so the
stack's own scripts and checks apply to it, and it must confirm whatever a
person would be asked to confirm. For example, in Claude Code:

```sh
claude mcp add refunds -- elmsley mcp "$PWD/examples/refunds"
```

`elmsley serve` also offers the stack at `/mcp` (MCP over HTTP) to the agents
listed in the `mcp:` section of `elmsley.yaml`. Each agent has its own bearer
token, read from the environment, and its own role. Tools follow edits as
they're made, and requests from other web origins are refused:

```sh
claude mcp add --transport http refunds http://localhost:8080/mcp \
  --header "Authorization: Bearer $OPS_AGENT_TOKEN"
```

**Work with Patter from the terminal.**

```sh
elmsley run examples/fizzbuzz.pat fizzbuzz 15   # run a script; notify prints, ask reads stdin
elmsley check examples/refunds                  # find mistakes without running anything
elmsley fmt -l -w examples                      # format in the one canonical style
```

## Documentation

- [docs/stack-format.md](docs/stack-format.md): how a stack is laid out on disk
- [docs/patter-grammar.md](docs/patter-grammar.md): the Patter language
- [docs/patter-semantics.md](docs/patter-semantics.md): what Patter programs mean, and what the checker reports
- [DESIGN.md](DESIGN.md): the design; [TODO.md](TODO.md): what is done and what is next

## Development

Requires Go 1.27 or later.

```sh
go build ./... && go vet ./...
go test ./...
go run ./cmd/elmsley serve examples/refunds
```

The browser client is TypeScript in [web/src](web/src), built by esbuild's Go
API into `web/dist` (committed and embedded in the binary). After changing it,
run `go generate ./web`; `cd web && npm install && npm run check` type-checks it.
[CLAUDE.md](CLAUDE.md) describes the architecture, the optional Postgres and
live-AI tests, and other details.

Pushing a `v*` tag releases with [GoReleaser](https://goreleaser.com): binaries
on GitHub, a [ko](https://ko.build) image on `ghcr.io`, and a Homebrew cask in
[richardwooding/homebrew-tap](https://github.com/richardwooding/homebrew-tap).
Try a release build locally with
`HOMEBREW_TAP_DEPLOY_KEY=x goreleaser release --snapshot --clean`.

## License

[Apache 2.0](LICENSE)
