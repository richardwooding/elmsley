# The AI assistant

With Anthropic credentials (`ANTHROPIC_API_KEY`, an `ant auth login` session,
or `ai.api_key` in `elmsley.yaml`), `elmsley serve` offers an AI panel in the
editor. Describe what you want built; the assistant works on a private copy
of the stack and proposes the changes, which you review before anything is
saved.

It keeps records in backgrounds, Elmsley's record types: a background with
typed fields on a `sqlite` source, a handful of sample records, a card for
each record and a list card with a table. While it works the assistant can:

- **read and check** the stack's scripts, and run the Patter checker;
- **look at the cards** it lays out, drawn in headless Chrome, when Chrome
  is installed where `serve` runs;
- **search the web** and read pages, for facts it doesn't have: real
  recipes, an API's documentation, reference data;
- **use MCP servers** you configure: your own services, through the
  [Model Context Protocol](https://modelcontextprotocol.io).

**Watch it build.** While the assistant works, the card area shows its
working copy, redrawn after every change it makes: new and changed parts
appear with a brief glow, and the view follows it from card to card. A
banner says it's a preview; the card can't be used until you apply or
discard the proposal, and nothing is saved before you apply.

Each step shows in the panel as it happens ("Searched the web for …", "Used
github: search_issues"), and the result shows the tokens used and an
estimated cost, web searches included ($10 per 1,000). Scripts' `ask ai`
does not search the web or use MCP servers.

## Settings

```yaml
# elmsley.yaml
ai:
  model: claude-opus-5-5                 # default
  web: true                              # search and read the web; default true
  mcp_servers:
    - name: github                       # remote: Anthropic's MCP connector reaches it
      url: https://example.com/mcp       # https only; must be reachable from the internet
      token: ${GITHUB_MCP_TOKEN}         # optional bearer token, from the environment
    - name: files                        # local: Elmsley runs it and connects over stdio
      command: [npx, -y, "@modelcontextprotocol/server-filesystem", /srv/recipes]
      env: { LOG_LEVEL: warn }           # optional
```

- **Remote** servers (`url`) are called by Anthropic's servers, so they must
  be on the public internet. Their tools come as a toolset.
- **Local** servers (`command`) run on the machine running `serve`, started
  the first time the assistant works and stopped with `serve`. Their tools
  are offered as `server__tool`. A server that won't start is reported in the
  panel, and the assistant carries on without it.
- Names are lower-case kebab-case. Secrets belong in the environment
  (`${NAME}`), never in the file itself.

Without an `elmsley.yaml` the assistant may search the web and has no MCP
servers. Adding a workspace also makes `serve` use live data: a stack whose
sources are `sqlite` needs nothing more in it, but `postgres` and `rest`
sources then need their `url`s (see [Where records live](data.md)).

**Why only the assistant.** Its changes are reviewed before they're saved,
so what it reads on the web or gets from an MCP server can't change a stack
on its own. Scripts run for everyone who uses a stack, without review.
