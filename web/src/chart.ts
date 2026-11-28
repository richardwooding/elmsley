// Chart parts: a single-series bar or line chart drawn as SVG, with a
// tooltip on hover and focus and a table view of the same rows.

import type { PartView } from "./protocol";
import { display, humanize } from "./render";
import { el } from "./ui";

const SVG = "http://www.w3.org/2000/svg";

interface Point {
  x: string;
  y: number;
}

export interface ChartSpec {
  type: "bar" | "line";
  x: string;
  y: string;
  points: Point[];
}

function svg<K extends keyof SVGElementTagNameMap>(tag: K, attrs: Record<string, string | number> = {}): SVGElementTagNameMap[K] {
  const node = document.createElementNS(SVG, tag);
  for (const [k, v] of Object.entries(attrs)) node.setAttribute(k, String(v));
  return node;
}

/**
 * chartSpec reads a chart part: its rows are its value, and its props name the
 * columns. Without props, x is the first text column and y the first numeric one.
 */
export function chartSpec(p: PartView): ChartSpec | null {
  const rows = (Array.isArray(p.value) ? p.value : []).filter((r): r is Record<string, unknown> => !!r && typeof r === "object");
  const cols = p.columns?.length ? p.columns : Object.keys(rows[0] ?? {});
  const first = (c: string) => rows.map((r) => r[c]).find((v) => v != null);
  const prop = (k: string) => (typeof p.props?.[k] === "string" ? (p.props[k] as string) : "");
  const x = prop("x") || cols.find((c) => typeof first(c) === "string") || cols[0];
  const y = prop("y") || cols.find((c) => typeof first(c) === "number");
  if (!x || !y) return null;
  const points = rows.flatMap((r) => {
    const v = typeof r[y] === "number" ? r[y] : Number(r[y]);
    return r[y] == null || r[y] === "" || !Number.isFinite(v) ? [] : [{ x: display(r[x]), y: v as number }];
  });
  return { type: prop("type") === "line" ? "line" : "bar", x, y, points };
}

/** niceTicks returns about n round tick values covering 0 and the data. */
export function niceTicks(min: number, max: number, n = 4): number[] {
  min = Math.min(0, min);
  max = Math.max(0, max);
  if (min === max) max = 1;
  const raw = (max - min) / n;
  const mag = 10 ** Math.floor(Math.log10(raw));
  const step = [1, 2, 2.5, 5, 10].map((m) => m * mag).find((s) => s >= raw) ?? 10 * mag;
  const out: number[] = [];
  for (let v = Math.floor(min / step) * step; v <= Math.ceil(max / step) * step + step / 2; v += step) out.push(Number(v.toPrecision(12)));
  return out;
}

const compact = new Intl.NumberFormat(undefined, { notation: "compact", maximumFractionDigits: 1 });
const full = new Intl.NumberFormat(undefined, { maximumFractionDigits: 2 });

/** mountChart builds a chart part in wrap and returns its update function. */
export function mountChart(wrap: HTMLElement): (p: PartView) => void {
  const caption = el("div", { class: "table-caption chart-caption" });
  const toggle = el("button", { type: "button", class: "chart-toggle", "aria-pressed": "false" }, "Table");
  const head = el("div", { class: "chart-head" }, caption, toggle);
  const plot = el("div", { class: "chart-plot" });
  const tip = el("div", { class: "chart-tip", role: "tooltip", hidden: "" });
  const table = el("div", { class: "table-scroll chart-table", hidden: "" });
  wrap.append(head, plot, table);
  plot.append(tip);

  let last: PartView | null = null;
  let showTable = false;
  toggle.addEventListener("click", () => {
    showTable = !showTable;
    toggle.setAttribute("aria-pressed", String(showTable));
    toggle.textContent = showTable ? "Chart" : "Table";
    if (last) draw(last);
  });
  // Redraw when the plot's size changes (not on every observation).
  let size = "";
  new ResizeObserver(() => {
    const now = `${plot.clientWidth}x${plot.clientHeight}`;
    if (now === size) return;
    size = now;
    if (last && !showTable) draw(last);
  }).observe(plot);

  function showTip(target: SVGElement, pt: Point, spec: ChartSpec, cx: number, cy: number) {
    tip.replaceChildren(el("div", { class: "chart-tip-x" }, pt.x || "—"), el("div", {}, `${humanize(spec.y)}: `, el("strong", {}, full.format(pt.y))));
    tip.hidden = false;
    const w = plot.clientWidth;
    tip.style.left = `${Math.min(Math.max(cx, 60), w - 60)}px`;
    tip.style.top = `${cy}px`;
    target.classList.add("active");
  }
  function hideTip(target: SVGElement) {
    tip.hidden = true;
    target.classList.remove("active");
  }

  function draw(p: PartView) {
    const spec = chartSpec(p);
    caption.textContent = p.label;
    caption.hidden = !p.label;
    plot.hidden = showTable;
    table.hidden = !showTable;
    tip.hidden = true;
    // A redraw keeps keyboard focus on the same mark.
    const old = plot.querySelector("svg");
    const focused = old ? [...old.querySelectorAll(".chart-mark")].indexOf(document.activeElement as Element) : -1;
    old?.remove();
    plot.querySelector(".table-empty")?.remove();
    if (!spec || spec.points.length === 0) {
      table.replaceChildren(el("div", { class: "table-empty" }, "No data"));
      plot.append(el("div", { class: "table-empty" }, "No data"));
      return;
    }
    if (showTable) {
      table.replaceChildren(
        el(
          "table",
          { class: "table" },
          el("thead", {}, el("tr", {}, el("th", { scope: "col" }, humanize(spec.x)), el("th", { scope: "col", class: "num" }, humanize(spec.y)))),
          el("tbody", {}, ...spec.points.map((pt) => el("tr", {}, el("td", {}, pt.x), el("td", { class: "num" }, full.format(pt.y))))),
        ),
      );
      return;
    }

    const W = Math.max(plot.clientWidth, 120);
    const H = Math.max(plot.clientHeight, 80);
    const ys = spec.points.map((pt) => pt.y);
    const ticks = niceTicks(Math.min(...ys), Math.max(...ys));
    const lo = ticks[0];
    const hi = ticks[ticks.length - 1];
    const left = Math.max(...ticks.map((t) => compact.format(t).length)) * 7 + 12;
    const m = { top: 12, right: 8, bottom: 24, left };
    const iw = W - m.left - m.right;
    const ih = H - m.top - m.bottom;
    const yAt = (v: number) => m.top + ih - ((v - lo) / (hi - lo)) * ih;
    const n = spec.points.length;
    const band = iw / n;
    const xAt = (i: number) => m.left + band * (i + 0.5);

    const root = svg("svg", { class: "chart", width: W, height: H, viewBox: `0 0 ${W} ${H}`, role: "img" });
    const title = svg("title");
    title.textContent = `${p.label || "Chart"}: ${humanize(spec.y)} by ${humanize(spec.x)}, ${n} ${n === 1 ? "value" : "values"}`;
    root.append(title);
    root.setAttribute("aria-label", title.textContent);

    for (const t of ticks) {
      const y = Math.round(yAt(t)) + 0.5;
      root.append(svg("line", { class: t === 0 ? "chart-base" : "chart-grid", x1: m.left, x2: W - m.right, y1: y, y2: y }));
      const label = svg("text", { class: "chart-axis", x: m.left - 6, y, "text-anchor": "end", "dominant-baseline": "middle" });
      label.textContent = compact.format(t);
      root.append(label);
    }
    // Category labels: as many as fit without overlapping.
    const every = Math.max(1, Math.ceil(n / Math.max(1, Math.floor(iw / 72))));
    spec.points.forEach((pt, i) => {
      if (i % every) return;
      const label = svg("text", { class: "chart-axis", x: xAt(i), y: H - 6, "text-anchor": "middle" });
      const max = Math.max(4, Math.floor((band * every) / 7));
      label.textContent = pt.x.length > max ? `${pt.x.slice(0, max - 1)}…` : pt.x;
      root.append(label);
    });

    const zero = yAt(Math.max(lo, Math.min(0, hi)));
    if (spec.type === "line") {
      const d = spec.points.map((pt, i) => `${i ? "L" : "M"}${xAt(i).toFixed(1)},${yAt(pt.y).toFixed(1)}`).join("");
      root.append(svg("path", { class: "chart-line", d }));
    }
    spec.points.forEach((pt, i) => {
      const g = svg("g", { class: "chart-mark", tabindex: 0, role: "graphics-symbol", "aria-label": `${pt.x}: ${full.format(pt.y)}` });
      const x = xAt(i);
      const y = yAt(pt.y);
      if (spec.type === "bar") {
        const w = Math.min(24, Math.max(2, band - 4));
        const h = Math.abs(zero - y);
        const r = Math.min(4, w / 2, h);
        // Rounded at the data end, square at the baseline.
        const up = pt.y >= 0;
        const x0 = x - w / 2;
        const s = up ? 1 : -1;
        const d = `M${x0},${zero}V${y + s * r}Q${x0},${y} ${x0 + r},${y}H${x0 + w - r}Q${x0 + w},${y} ${x0 + w},${y + s * r}V${zero}Z`;
        g.append(svg("path", { class: "chart-bar", d }));
      } else {
        g.append(svg("circle", { class: "chart-dot", cx: x, cy: y, r: 4 }));
      }
      // A hit target the full height of the band, behind the mark.
      g.prepend(svg("rect", { class: "chart-hit", x: x - band / 2, y: m.top, width: band, height: ih }));
      const on = () => showTip(g, pt, spec, x, Math.min(y, zero));
      const off = () => hideTip(g);
      g.addEventListener("pointerenter", on);
      g.addEventListener("pointerleave", off);
      g.addEventListener("focus", on);
      g.addEventListener("blur", off);
      root.append(g);
    });
    plot.prepend(root);
    if (focused >= 0) root.querySelectorAll<SVGGElement>(".chart-mark")[focused]?.focus();
  }

  // Redraw only when what the chart shows changes, so a view that leaves it
  // alone keeps the focused bar and its tooltip.
  let key = "";
  return (p) => {
    last = p;
    const k = JSON.stringify([p.label, p.value, p.columns, p.props]);
    if (k === key) return;
    key = k;
    draw(p);
  };
}
