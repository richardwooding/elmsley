# Design tokens

The web client's look comes from CSS custom properties in `web/src/app.css`.
New styles use them rather than raw values, so the client stays on one type
scale, one spacing grid and one palette, in both themes.

## Type

| Token | Size | For |
|---|---|---|
| `--fs-xs` | 11px | chart axes, tiny captions |
| `--fs-sm` | 12px | field labels, captions, the inspector |
| `--fs-md` | 13px | tables, notes, secondary controls |
| `--fs-base` | 14px | body text and controls |
| `--fs-lg` | 16px | inspector titles, emphasis |
| `--fs-xl` | 18px | heading text parts |
| `--fs-2xl` | 22px | the card's title |

`--font-sans` is the system font; `--font-mono` is for code and paths. Body
text is 14px at 1.45 line height.

## Spacing

A 4px grid: `--sp-1` 4px, `--sp-2` 8px, `--sp-3` 12px, `--sp-4` 16px,
`--sp-5` 20px, `--sp-6` 24px, `--sp-7` 32px. Gaps, padding and margins use
these; 1–2px hairlines and borders are the exception. Card parts sit on a
12-column grid of rows at least `--row` (52px) tall (they grow to fit text) with 8px by 12px gutters and 16px of
padding. A labelled field fits one row: a 12px label at line height 1.2
(about 14px), 4px, and a `--control` (32px) input. Inputs, selects and
buttons are all `--control` tall (44px on a phone, for touch). A table's
border ends after its last row rather than filling its part. On a phone parts stack in one
column, except a row of buttons, which keeps its columns (8px apart).

## Colour

Themed tokens are redefined for dark mode; the two dark copies must match
(`TestDarkTokensMatch`).

- Surfaces: `--bg`, `--surface`, `--surface-2`, borders `--border`, `--border-strong`.
- Text: `--text`, `--text-2`, `--text-3`, all at least 4.5:1 on every surface.
- Accent: `--accent` (fills), `--accent-text` (text on it), `--accent-soft`
  (selected backgrounds), `--accent-ink` (accent-coloured text, 4.5:1). A
  stack's own accent replaces these through `--sl-*`/`--sd-*` (`accent.ts`),
  which adjusts shades to keep the contrast.
- Status: `--danger`, `--danger-fill`, `--warn`, `--warn-soft`, `--warn-text`,
  and the text tones `--tone-info`, `--tone-success`, `--tone-warning`,
  `--tone-danger` (edges, tints and icons only; words keep text colours).
- Charts: `--series-1` to `--series-8`, a colour-blind-checked categorical
  palette in fixed order; one series uses the accent.
