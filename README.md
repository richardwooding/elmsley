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

## Stacks

A stack is a directory of YAML and Patter files; see
[docs/stack-format.md](docs/stack-format.md) and the example in
[examples/refunds](examples/refunds).
