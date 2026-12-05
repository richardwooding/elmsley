# Calculator

The smallest complete Elmsley stack: a pocket calculator on one card.

```sh
elmsley serve examples/calculator
```

It adds, subtracts, multiplies and divides, left to right as a pocket
calculator does (2 + 3 × 4 is 20), with **±** to change the sign, **%** to
divide by 100 and **C** to start again. Above the display, a smaller line
shows the sum so far.

## How it works

- **`stack.yaml`** names the stack, its one card and its accent colour, and
  lets AI agents press the keys over MCP (`elmsley mcp examples/calculator`).
- **`cards/calculator/card.yaml`** lays out the parts on the 12-column grid:
  the display and the sum line (text parts, aligned right), nineteen key
  buttons, and three hidden text parts that hold the state between clicks.
- **`cards/calculator/card.pat`** is the script. Each button's label says
  what the key does, so there are no per-button scripts: a click on any key
  travels up from the button to the card, where one `on click` handler reads
  `the target.label` and sends a message such as `digit` or `operator`.
  Results are rounded to 10 places, so 0.1 + 0.2 shows 0.3.

Things to try in edit mode (`?edit`): add a **√** key and handle it in
`on click`, or ask the AI panel to add a memory key.
