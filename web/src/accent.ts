// A stack's accent colour, turned into the client's accent tokens for both
// themes with contrast kept: buttons filled with the accent keep their text
// at 4.5:1, and accent-coloured text keeps 4.5:1 on every surface, however
// pale or dark the colour chosen.

type RGB = [number, number, number];

// The surfaces accent-coloured text sits on, from app.css.
const LIGHT_SURFACES = ["#f7f7f8", "#ffffff", "#f2f2f4"];
const DARK_SURFACES = ["#111114", "#18181c", "#1f1f24"];
const LIGHT_TEXT = "#ffffff";
const DARK_TEXT = "#0e0f1a";

function parse(hex: string): RGB {
  const n = parseInt(hex.slice(1), 16);
  return [(n >> 16) & 255, (n >> 8) & 255, n & 255];
}

function hex(c: RGB): string {
  return "#" + c.map((v) => Math.round(Math.min(255, Math.max(0, v))).toString(16).padStart(2, "0")).join("");
}

function luminance([r, g, b]: RGB): number {
  const lin = (v: number) => {
    const s = v / 255;
    return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
  };
  return 0.2126 * lin(r) + 0.7152 * lin(g) + 0.0722 * lin(b);
}

/** contrast is the WCAG contrast ratio of two colours. */
export function contrast(a: string, b: string): number {
  const [x, y] = [luminance(parse(a)), luminance(parse(b))].sort((p, q) => q - p);
  return (x + 0.05) / (y + 0.05);
}

/** mix blends a towards b by t (0: a, 1: b). */
function mix(a: string, b: string, t: number): string {
  const [x, y] = [parse(a), parse(b)];
  return hex([0, 1, 2].map((i) => x[i] + (y[i] - x[i]) * t) as RGB);
}

/** until moves colour towards target in small steps until ok, or reaches it. */
function until(colour: string, target: string, ok: (c: string) => boolean): string {
  for (let t = 0; t <= 1; t += 0.02) {
    const c = mix(colour, target, t);
    if (ok(c)) return c;
  }
  return target;
}

export interface AccentTokens {
  accent: string;
  accentText: string;
  accentSoft: string;
  accentInk: string;
  guide: string;
  guideLine: string;
}

/** accentTokens derives one theme's accent tokens from a stack's accent. */
export function accentTokens(accent: string, dark: boolean): AccentTokens {
  const text = dark ? DARK_TEXT : LIGHT_TEXT;
  // The button fill: the accent, made darker (light theme) or lighter (dark
  // theme) only as far as its text needs.
  const fill = until(dark ? mix(accent, "#ffffff", 0.15) : accent, dark ? "#ffffff" : "#000000", (c) => contrast(c, text) >= 4.5);
  // The soft tint behind selected items, which accent text also sits on.
  const soft = mix(dark ? "#18181c" : "#ffffff", accent, dark ? 0.18 : 0.1);
  const surfaces = [...(dark ? DARK_SURFACES : LIGHT_SURFACES), soft];
  const ink = until(accent, dark ? "#ffffff" : "#000000", (c) => surfaces.every((s) => contrast(c, s) >= 4.5));
  const [r, g, b] = parse(fill);
  return {
    accent: fill,
    accentText: text,
    accentSoft: soft,
    accentInk: ink,
    guide: `rgb(${r} ${g} ${b} / ${dark ? 0.08 : 0.07})`,
    guideLine: `rgb(${r} ${g} ${b} / ${dark ? 0.3 : 0.25})`,
  };
}

const NAMES: [keyof AccentTokens, string][] = [
  ["accent", "accent"],
  ["accentText", "accent-text"],
  ["accentSoft", "accent-soft"],
  ["accentInk", "accent-ink"],
  ["guide", "guide"],
  ["guideLine", "guide-line"],
];

/** applyAccent sets a stack's accent on <html>, or clears it for Elmsley's. */
export function applyAccent(accent: string | undefined): void {
  const style = document.documentElement.style;
  for (const [prefix, dark] of [["--sl-", false], ["--sd-", true]] as const) {
    const tokens = accent && /^#[0-9a-f]{6}$/i.test(accent) ? accentTokens(accent.toLowerCase(), dark) : null;
    for (const [key, name] of NAMES) {
      if (tokens) style.setProperty(prefix + name, tokens[key]);
      else style.removeProperty(prefix + name);
    }
  }
}
