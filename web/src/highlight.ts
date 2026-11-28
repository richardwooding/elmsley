// Patter syntax highlighting for the script editor, following the lexical
// rules in docs/patter-grammar.md §2.

import { el } from "./ui";

/** Reserved keywords (grammar §2.5). */
const KEYWORDS = new Set(
  (
    "ai and as ask catch confirm contains delete each else empty end exit false for from function go if in is " +
    "mod new next not notify of on or pass query repeat request return save send set sql the then throw times " +
    "to true try while with"
  ).split(" "),
);

/** Words that are keywords in some positions; shown quietly everywhere. */
const CONTEXTUAL = new Set(
  (
    "current record card stack background user date time target field button table chart image text embed " +
    "first previous last where order by limit offset asc desc get post put patch"
  ).split(" "),
);

export type TokenKind = "kw" | "ctx" | "name" | "str" | "num" | "com" | "plain";

export interface Token {
  kind: TokenKind;
  text: string;
  col: number; // 1-based
}

/** tokenizeLine splits one line of Patter into tokens, whitespace included as plain. */
export function tokenizeLine(line: string): Token[] {
  const out: Token[] = [];
  let i = 0;
  let prevWord = "";
  const push = (kind: TokenKind, text: string) => out.push({ kind, text, col: i + 1 });
  while (i < line.length) {
    const rest = line.slice(i);
    let m: RegExpExecArray | null;
    if (rest.startsWith("--")) {
      push("com", rest);
      break;
    } else if (rest[0] === '"') {
      // A string runs to the closing quote, skipping escapes, or to the end of the line.
      let j = 1;
      while (j < rest.length && rest[j] !== '"') j += rest[j] === "\\" ? 2 : 1;
      const text = rest.slice(0, Math.min(j + 1, rest.length));
      push("str", text);
      i += text.length;
      prevWord = "";
      continue;
    } else if ((m = /^[0-9][0-9_]*(\.[0-9][0-9_]*)?/.exec(rest))) {
      push("num", m[0]);
    } else if ((m = /^[A-Za-z_][A-Za-z0-9_]*/.exec(rest))) {
      const w = m[0];
      const after = out.length > 0 && out[out.length - 1].text === "." ? "." : prevWord;
      let kind: TokenKind = "plain";
      if (after === ".") kind = "plain";
      else if (prevWord === "on" || prevWord === "function" || prevWord === "end") kind = "name";
      else if (KEYWORDS.has(w)) kind = "kw";
      else if (CONTEXTUAL.has(w)) kind = "ctx";
      push(kind, w);
      prevWord = w;
      i += w.length;
      continue;
    } else if ((m = /^\s+/.exec(rest))) {
      push("plain", m[0]);
      i += m[0].length;
      continue;
    } else {
      push("plain", rest[0]);
      i += 1;
      prevWord = "";
      continue;
    }
    i += m[0].length;
    prevWord = "";
  }
  return out;
}

export interface Mark {
  line: number;
  col: number;
  severity: string;
  message: string;
}

/**
 * renderCode returns one block per line of src, highlighted. A line with
 * a mark is tinted, and the token at the mark's column is underlined.
 */
export function renderCode(src: string, marks: Mark[]): HTMLElement[] {
  return src.split("\n").map((line, n) => {
    const here = marks.filter((m) => m.line === n + 1);
    const worst = here.some((m) => m.severity === "error") ? "error" : here.length ? "warning" : "";
    const spans = tokenizeLine(line).map((t) => {
      const marked = here.find((m) => m.col >= t.col && m.col < t.col + t.text.length && t.text.trim() !== "");
      const cls = [t.kind !== "plain" ? `tok-${t.kind}` : "", marked ? `mark-${marked.severity}` : ""].filter(Boolean).join(" ");
      return cls ? el("span", { class: cls }, t.text) : document.createTextNode(t.text);
    });
    return el("div", { class: worst ? `code-line line-${worst}` : "code-line" }, ...spans);
  });
}
