# Ballast & Bounty

*A trading game for one season above the clouds, built as an
[Elmsley](https://github.com/richardwooding/elmsley) stack.*

You captain the **Wren**, a battered cargo airship, among five floating
islands. You start with $800, a hold for 20 crates, and twenty days. Buy where
the island makes it cheap, fly it to where people want it, and sell. Chase
rumours of shortages, ride out squalls, and decide whether to pay the sky
raiders or fight them. Finish the season with **$20,000** and the Guild grants
you a charter. Lose the ship and the Guild writes you down for nothing.

Every move is a decision with a cost: a fuller hold burns more lift gas, a big
order pushes the price against you, a two-day crossing is a second day of
weather, and money spent on the hull is money not in the hold.

## How to play

- **New game** asks for your captain's name. You start docked at Port Halcyon
  on day 1 of 20.
- **Buy** and **Sell** each good at the island you're moored at. You'll be asked
  how many crates: type a number, or `max`. Each crate you buy pushes that
  island's price up 1%, and each crate you sell pushes it down 1%, so dumping
  a full hold in one market costs you.
- **Sail to** another island. Neighbours around the ring (Halcyon,
  Cinderreach, Ironspire, Gullhaven, Mistfall, and back to Halcyon) are one day
  apart. Islands across the ring are two days apart. Lift gas costs $20 a day
  plus $1 a day for each crate aboard. The button shows the days and the cost.
- **Each day aloft** rolls for what happens:
  - a squall damages the hull and may throw crates overboard;
  - sky raiders demand 15% of your purse and cargo. If you pay and the purse
    falls short, they take crates instead. If you fight, a sound hull improves
    your odds. Win and you take their loot. Lose and they damage the hull and
    take some cargo;
  - you may find drifting salvage;
  - or you have a quiet day.
- **Prices** depend on the island (see the Almanac for what each one makes and
  wants) and drift up to 20% either way on each visit. **Rumours** heard on
  arrival come true. A *shortage* multiplies a good's price at an island by 2
  to 3 for a few days. A *glut* cuts it to about 35–50%.
- **Repair the hull** at $6 a point. At 0% the Wren is wrecked: game over, and
  the ledger records a purse of $0.
- **Expand the hold** adds 10 crates. It costs $1,500, then $3,000, then
  $4,500, and you can do it at most three times.
- **Finish and record your score** (on day 20) sells everything aboard at the
  island's prices, ends the game and writes it in the Guild ledger. Before
  then the same button reads **End the game early**, and asks you to confirm.
- **Winning and losing:**
  - finish with $20,000 or more and you're *chartered*: a win;
  - finish with less and you're *grounded*;
  - end up docked with no cargo and under $20 and you're *stranded*;
  - lose the hull and you're *wrecked*.

  Every finished season is written to the **Guild ledger**, the high-score
  table on the bridge and in the Almanac.

## Install

```sh
brew install --cask richardwooding/tap/elmsley
```

## Run it

```sh
elmsley serve .
```

Then open <http://localhost:8080>. The game runs on the `seed/` data in
memory, so you don't need a database. To keep the Guild ledger in Postgres
and share it between players, see `elmsley.example.yaml` and `schema.sql`.

`elmsley check .` and `elmsley fmt -l .` both print nothing.

## Let an AI agent play

The stack has an `mcp:` section, so `elmsley mcp` serves it to agents over
stdio. Every button is a tool (`bridge_new_game`, `bridge_buy_orchids`,
`bridge_sail_gullhaven`, `bridge_pay_toll`, `bridge_fight`, `bridge_retire`, and
so on). The agent can also read the Guild ledger (`list_captain`). To add it
to Claude Code:

```sh
claude mcp add trader -- elmsley mcp "$PWD"
```

Each action returns the `screen`: the day, place, purse, hull and hold, the
ship's log, every market line and every button's label and whether it's
enabled. Before a game only the introduction and the season's buttons show. That's all
an agent needs to play. A few calls need extra arguments:

- buying and selling ask "how many?", so pass `answers: ["max"]` or
  `answers: ["12"]`;
- New game asks for a name;
- retiring early, or starting over mid-season, asks to confirm, so pass
  `confirm: true`.

## Elmsley features it uses

- **Cards and parts as a game board:**
  - one card (*The Bridge*) holds 22 buttons, the market lines and the
    ship's log, in sections under heading text parts (`style: heading`);
  - scripts change buttons' `label`, `enabled` and `visible` as the game moves
    on, looping over goods and islands with computed part names
    (`button named ("sell-" & g)`). Sail buttons show the days and gas cost,
    the Pay and Fight buttons appear only during a raid, and the market,
    sailing and ship sections only during a game; hidden parts leave no gap;
  - a second card (*Almanac*) holds the rules beside a picture of the Wren
    (an SVG in the stack's `assets/`), a table of the islands built from the
    game's data, and the full ledger.
- **Game state in a hidden part:** the whole voyage is one Patter record kept
  in a hidden text part. Each browser tab, or each agent, has its own game.
- **Patter:**
  - the world (islands, goods, prices, distances) is a set of functions in
    `stack.pat`, which every script can call;
  - the game logic lives in the bridge's `card.pat`, and each button's script
    is one line;
  - handlers call each other's functions along the message path.
- **Standard library:**
  - `random.number` for prices, damage and loot;
  - `random.chance` for rumours, cargo losses and fights;
  - `random.pick` for which island and good a rumour concerns, what cargo is
    lost, and the ship's-log flavour;
  - `format.money` for every dollar amount;
  - `format.percent` for gluts;
  - `text.trim`, `text.lower` and `text.join`.
- **Dialogs:**
  - `ask` for quantities and the captain's name;
  - `confirm` before abandoning or retiring early;
  - `notify` for the verdict.
- **A bound background with seed data:**
  - the *Guild Ledger* background is bound to the `guild-ledger` source, and
    each finished season is saved there with `new record in` and `save`;
  - a `beforeSave` rule refuses a negative score;
  - `query … order by score desc limit 10` fills the high-score tables, and
    clicking a row opens that captain's record card.
- **MCP:** `records: read` plus an `actions` list naming every button, so an
  agent can play a whole season.

## Layout

```
stack.yaml                  name, start card, the ledger source, MCP actions
stack.pat                   the world: islands, goods, prices, distances
cards/bridge/               the game: card.yaml (board), card.pat (rules), parts/ (buttons)
cards/almanac/              rules, the islands, and the full ledger
backgrounds/captain/        the Guild ledger: one record per finished season
seed/captain.yaml           five past seasons to beat
schema.sql, elmsley.example.yaml   optional Postgres ledger
```
