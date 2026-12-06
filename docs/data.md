# Where records live

A stack's records (the data of its bound backgrounds) live in one of three
places, depending on how it runs. Scripts, queries and the editor behave the
same in all of them.

| Running | Records | Kept |
|---|---|---|
| `elmsley serve` or `mcp` with a workspace (`elmsley.yaml`) | its sources: SQLite, Postgres or a REST API | a sqlite source's file (default `.elmsley/data.db`), or the database |
| `elmsley serve` or `mcp` without one | the stack's `seed/` files, then a local SQLite file | `.elmsley/data.db` in the stack's folder |
| a desktop app (`elmsley export`) | the stack's `seed/` files, then a local SQLite file | `data.db` in the app's folder (see [Desktop apps](native-apps.md)) |

## Local data

Without a workspace, the first time a background is used its table is made
in `.elmsley/data.db` and filled from its `seed/` file; after that, what
people save is kept there, across restarts. `serve` and `mcp` can run on the
same stack at once and share it.

- **New sample data shows up** while nobody has changed a table: when the
  seed file changes (the AI or a person rewrote it), its records are
  replaced with the new ones. Once people save or delete a record there,
  their data stays, whatever the seed file says.
- **Start again** from the seed files: `elmsley serve --reset-data <stack>`,
  or delete `.elmsley/`.
- **Nothing to commit:** `.elmsley/` holds a `.gitignore`, so git leaves it
  out, and it is never part of an export (only the files the stack format
  owns are).
- **Throwaway data:** `--data memory` keeps the seed records in memory, as
  Elmsley did before, and loses changes on exit.

The tables follow the stack as it is edited: a new bound background gets a
table, seeded once; a new field gets a column, empty in existing records. A
removed field's column stays but is ignored, and a field whose type changes
is read as its new type. A **renamed field starts empty** in local data:
its saved values stay under the old name. The seed file is renamed with it,
so `--reset-data` brings back the seed values.

## The sqlite source kind

A stack that keeps its own data (a recipe book, a tracker) declares a
`sqlite` source, the default the AI chooses. Its records are in the same
local file whether or not the stack has a workspace, so nothing needs
setting up, and scripts can run `sql` against it like a Postgres source.

```yaml
sources:
  recipes:
    kind: sqlite        # stack.yaml; the workspace may give `path:` for another file
```

**Moving to Postgres.** Give each bound background a `table` (the AI does
this from the start), then change the source to `kind: postgres`, create
the tables in Postgres (`elmsley check --live` lists what is missing), and
add the source's `url` to `elmsley.yaml`. Queries mean the same on both;
scripts' own `sql` should keep to SQL both databases understand.

## Why SQLite

Local data needs a database that is one file, travels with an app, runs in
every Elmsley binary, and answers the same queries as Postgres.

- **SQLite** fits. Its pure-Go driver (`modernc.org/sqlite`) keeps Elmsley
  free of cgo, so one build runs on macOS, Linux and Windows, Intel and Arm.
  It is made for adding and changing records, handles two processes sharing
  a file, and its SQL is close to Postgres's: the same query compiler
  (`internal/data/sqlwhere`) serves both, with a few differences of
  dialect.
- **DuckDB** was considered. It is excellent for analysis over large
  tables, but its Go driver needs cgo and a large native library (breaking
  the cross-compiled release), and it suits occasional bulk reads better
  than many small edits from several sessions.
- **Postgres** stays the choice for shared, live data: point a workspace at
  it and the same stack runs on it unchanged.

Every store must answer queries exactly as the in-memory store does (empty
values behave like SQL NULL, comparisons are true or false):
`internal/data/storetest` runs the same queries against SQLite (always) and
Postgres (with `ELMSLEY_TEST_POSTGRES`).
