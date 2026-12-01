# Loan Desk

An Elmsley stack for running an equipment loan desk: the laptops, cameras,
microphones, lights and projectors an office lends to its staff.

It answers the questions a desk runs on: what is out, who has it, what is
late, and what is on the shelf right now. It takes returns (and sends damaged
kit for repair), extends loans, and chases late borrowers by email.

**Who would use it:** whoever looks after the kit cupboard, usually IT, office
operations or a studio manager, plus the managers who approve longer loans.

## What's in it

- **Dashboard** (start card): a one-line summary (items out, value of kit
  out, overdue, due this week, on the shelf, in repair), an **Overdue** table
  and a **Days overdue** chart, **Due back this week**, **On loan by category**,
  and **Available now**. Click any row to open it. **Remind everyone overdue**
  emails every late borrower not already reminded today.
- **Item** cards (15 assets): status, where it's kept, the longest loan
  allowed, replacement value, a live availability line, and loan history.
  **Check out** asks who, their email, their team and how many days, then
  creates the loan with its due date (`date.addDays`). Longer than the item's
  limit needs a manager.
- **Loan** cards (15 loans, 9 out, 4 overdue on 30 Nov 2026): a due status in
  words ("OVERDUE by 6 days"), **Mark returned** (asks the condition; damaged
  kit goes to repair), **Send reminder**, **Extend 7 days** (at most twice; an
  overdue loan extends from today), **Open item**, and the borrower's other
  loans.
- **Rules** (`beforeSave`): due dates can't precede the loan date, returned
  loans need a return date and condition, an open loan can't have a return
  date, asset tags start with `KIT-`, loan limits are 1 to 60 days, and an item
  can't be sent to repair or retired while someone still has it.

The seed data is dated around 30 November 2026, so what counts as overdue
depends on today's date.

## Install

```sh
brew install --cask richardwooding/tap/elmsley
```

## Run it

```sh
elmsley serve .
```

Then open http://localhost:8080. Add `?edit` (http://localhost:8080/?edit)
for edit mode, to change layouts, fields and scripts in the browser. Use
`--role manager` to act as a manager (for loans longer than an item's limit).

It runs on the `seed/` data, in memory, with no database or mail server.
Reminder emails are printed to the terminal instead of sent. To use Postgres
and real email, see `elmsley.example.yaml` and `schema.sql`.

Check and format the scripts with:

```sh
elmsley check .
elmsley fmt -l .
```

## Use it from an AI agent

The stack opts into MCP (`mcp:` in `stack.yaml`): agents can list, read,
create, update and delete items and loans (the same `beforeSave` rules apply),
and press three buttons: **Check out**, **Mark returned** and **Send
reminder**.

```sh
elmsley mcp .
# for example, in Claude Code:
claude mcp add loan-desk -- elmsley mcp "$PWD"
```

Then ask things like "what's overdue?", "check KIT-006 out to Frida Kahlo in
Marketing for 5 days", or "Ansel brought the Sony back, it's a bit worn".
Buttons that ask questions take their answers in `answers`, and confirmations
need `"confirm": true`.

Reminders are logged to the terminal instead of sent, unless the workspace
has an `email:` section; that holds for `elmsley mcp` as for `elmsley serve`.
(In v0.4.0, `elmsley mcp` over stdio had no mailer, so **Send reminder** said
email was not set up.)

## Elmsley features it shows off

- Two bound backgrounds (items and loans) on a declared Postgres source,
  running entirely on seed data, plus a dashboard card on an unbound background
- Queries with `where`, `order by` and `limit`, across backgrounds
  (a loan finds its item; an item finds its loans)
- Messages: `openCard`, `click`, table row clicks, a custom `refresh`
  message, and `send openCard` to redraw after a change
- Shared functions in `stack.pat`, reached along every message path
- The standard library: `date.addDays`, `date.daysBetween`, `date.format`,
  `text.lower`/`trim`/`split`/`join`/`startsWith`, `format.money`,
  `stats.sum` and `stats.mean` (the value of kit out, and how late loans are), and
  `email.send` with errors caught and reported
- Email templates (`emails/loan-overdue.yaml` and `loan-due-soon.yaml`),
  filled from the loan by `email.send(template:, data:)`
- `ask` and `confirm` dialogs, `try`/`catch`, role checks with `the user.role`
- `beforeSave` rules on both backgrounds
- Text parts, tables and bar charts, and buttons enabled only when they apply
- MCP: records read/write plus three button actions
