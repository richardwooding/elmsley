// Chart parts: a bar or line chart drawn as SVG, of one series (in the
// accent colour) or several (in the palette's fixed order, with a legend),
// with a tooltip on hover and focus and a table view of the same rows.

import type { PartView } from "./protocol";
import { display, emptyText, humanize } from "./render";
import { el } from "./ui";

const SVG = "http://www.w3.org/2000/svg";

/** Series is one field plotted across the categories; null marks a gap. */
interface Series {
  field: string;
  values: (number | null)[];
}

export interface ChartSpec {
  type: "bar" | "line";
  x: string;
  categories: string[];
  series: Series[]; // one, or several from a list in y
}

function svg<K extends keyof SVGElementTagNameMap>(tag: K, attrs: Record<string, string | number> = {}): SVGElementTagNameMap[K] {
  const node = document.createElementNS(SVG, tag);
  for (const [k, v] of Object.entries(attrs)) node.setAttribute(k, String(v));
  return node;
}

/**
 * chartSpec reads a chart part: its rows are its value, and its props name the
 * columns. Without props, x is the first text column and y the first numeric
 * one. y may list several fields, each a series.
 */
export function chartSpec(p: PartView): ChartSpec | null {
  const rows = (Array.isArray(p.value) ? p.value : []).filter((r): r is Record<string, unknown> => !!r && typeof r === "object");
  const cols = p.columns?.length ? p.columns : Object.keys(rows[0] ?? {});
  const first = (c: string) => rows.map((r) => r[c]).find((v) => v != null);
  const prop = (k: string) => (typeof p.props?.[k] === "string" ? (p.props[k] as string) : "");
  const x = prop("x") || cols.find((c) => typeof first(c) === "string") || cols[0];
  const listed = Array.isArray(p.props?.y) ? (p.props.y as unknown[]).filter((f): f is string => typeof f === "string").slice(0, 8) : [];
  const ys = listed.length ? listed : [prop("y") || cols.find((c) => typeof first(c) === "number")].filter((f): f is string => !!f);
  if (!x || ys.length === 0) return null;
  const num = (v: unknown) => {
    const n = typeof v === "number" ? v : Number(v);
    return v == null || v === "" || !Number.isFinite(n) ? null : n;
  };
  // Rows with no value in any series are left out.
  const kept = rows.filter((r) => ys.some((y) => num(r[y]) !== null));
  return {
    type: prop("type") === "line" ? "line" : "bar",
    x,
    categories: kept.map((r) => display(r[x])),
    series: ys.map((field) => ({ field, values: kept.map((r) => num(r[field])) })),
  };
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
  const legend = el("ul", { class: "chart-legend", hidden: "" });
  const plot = el("div", { class: "chart-plot" });
  const tip = el("div", { class: "chart-tip", role: "tooltip", hidden: "" });
  const table = el("div", { class: "table-scroll chart-table", hidden: "" });
  wrap.append(head, legend, plot, table);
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

  function showTip(target: SVGElement, i: number, spec: ChartSpec, cx: number, cy: number) {
    const rows = spec.series.flatMap((s, k) => {
      const v = s.values[i];
      if (v === null) return [];
      const name = el("span", {}, `${humanize(s.field)}: `);
      if (spec.series.length > 1) name.prepend(el("span", { class: `chart-swatch series-${k + 1}`, "aria-hidden": "true" }));
      return [el("div", {}, name, el("strong", {}, full.format(v)))];
    });
    tip.replaceChildren(el("div", { class: "chart-tip-x" }, spec.categories[i] || "—"), ...rows);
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
    const multi = (spec?.series.length ?? 0) > 1;
    caption.textContent = p.label;
    caption.hidden = !p.label;
    plot.hidden = showTable;
    table.hidden = !showTable;
    tip.hidden = true;
    // Several series get a legend; one is named by the caption.
    legend.hidden = !multi || showTable;
    legend.replaceChildren(
      ...(multi ? spec!.series.map((s, k) => el("li", {}, el("span", { class: `chart-swatch series-${k + 1}`, "aria-hidden": "true" }), humanize(s.field))) : []),
    );
    // A redraw keeps keyboard focus on the same mark.
    const old = plot.querySelector("svg");
    const focused = old ? [...old.querySelectorAll(".chart-mark")].indexOf(document.activeElement as Element) : -1;
    old?.remove();
    plot.querySelector(".table-empty")?.remove();
    if (!spec || spec.categories.length === 0) {
      table.replaceChildren(el("div", { class: "table-empty" }, emptyText(p.label, "data")));
      plot.append(el("div", { class: "table-empty" }, emptyText(p.label, "data")));
      return;
    }
    if (showTable) {
      table.replaceChildren(
        el(
          "table",
          { class: "table" },
          el("thead", {}, el("tr", {}, el("th", { scope: "col" }, humanize(spec.x)), ...spec.series.map((s) => el("th", { scope: "col", class: "num" }, humanize(s.field))))),
          el(
            "tbody",
            {},
            ...spec.categories.map((c, i) =>
              el("tr", {}, el("td", {}, c), ...spec.series.map((s) => el("td", { class: "num" }, s.values[i] === null ? "" : full.format(s.values[i]!)))),
            ),
          ),
        ),
      );
      return;
    }

    const W = Math.max(plot.clientWidth, 120);
    const H = Math.max(plot.clientHeight, 80);
    const all = spec.series.flatMap((s) => s.values.filter((v): v is number => v !== null));
    const ticks = niceTicks(Math.min(...all), Math.max(...all));
    const lo = ticks[0];
    const hi = ticks[ticks.length - 1];
    const left = Math.max(...ticks.map((t) => compact.format(t).length)) * 7 + 12;
    const m = { top: 12, right: 8, bottom: 24, left };
    const iw = W - m.left - m.right;
    const ih = H - m.top - m.bottom;
    const yAt = (v: number) => m.top + ih - ((v - lo) / (hi - lo)) * ih;
    const n = spec.categories.length;
    const band = iw / n;
    const xAt = (i: number) => m.left + band * (i + 0.5);

    const root = svg("svg", { class: "chart", width: W, height: H, viewBox: `0 0 ${W} ${H}`, role: "img" });
    const title = svg("title");
    const what = spec.series.map((s) => humanize(s.field)).join(", ");
    title.textContent = `${p.label || "Chart"}: ${what} by ${humanize(spec.x)}, ${n} ${n === 1 ? "value" : "values"}`;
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
    spec.categories.forEach((c, i) => {
      if (i % every) return;
      const label = svg("text", { class: "chart-axis", x: xAt(i), y: H - 6, "text-anchor": "middle" });
      const max = Math.max(4, Math.floor((band * every) / 7));
      label.textContent = c.length > max ? `${c.slice(0, max - 1)}…` : c;
      root.append(label);
    });

    const zero = yAt(Math.max(lo, Math.min(0, hi)));
    const colour = (k: number) => (multi ? `series-${k + 1}` : "series-accent");
    if (spec.type === "line") {
      spec.series.forEach((s, k) => {
        let d = "";
        let pen = "M";
        s.values.forEach((v, i) => {
          if (v === null) {
            pen = "M"; // a gap where a value is missing
            return;
          }
          d += `${pen}${xAt(i).toFixed(1)},${yAt(v).toFixed(1)}`;
          pen = "L";
        });
        root.append(svg("path", { class: `chart-line ${colour(k)}`, d }));
      });
    }
    // Bars side by side in each category, 2px apart.
    const groupW = Math.min(24 * spec.series.length + 2 * (spec.series.length - 1), Math.max(2, band - 4));
    const barW = Math.max(2, (groupW - 2 * (spec.series.length - 1)) / spec.series.length);
    spec.categories.forEach((c, i) => {
      const values = spec.series.map((s) => s.values[i]);
      const label = spec.series
        .flatMap((s, k) => (values[k] === null ? [] : [`${multi ? humanize(s.field) + " " : ""}${full.format(values[k]!)}`]))
        .join(", ");
      const g = svg("g", { class: "chart-mark", tabindex: 0, role: "graphics-symbol", "aria-label": `${c}: ${label}` });
      const x = xAt(i);
      let top = zero;
      spec.series.forEach((_, k) => {
        const v = values[k];
        if (v === null) return;
        const y = yAt(v);
        top = Math.min(top, y);
        if (spec.type === "bar") {
          const x0 = x - groupW / 2 + k * (barW + 2);
          const h = Math.abs(zero - y);
          const r = Math.min(4, barW / 2, h);
          // Rounded at the data end, square at the baseline.
          const sgn = v >= 0 ? 1 : -1;
          const d = `M${x0},${zero}V${y + sgn * r}Q${x0},${y} ${x0 + r},${y}H${x0 + barW - r}Q${x0 + barW},${y} ${x0 + barW},${y + sgn * r}V${zero}Z`;
          g.append(svg("path", { class: `chart-bar ${colour(k)}`, d }));
        } else {
          g.append(svg("circle", { class: `chart-dot ${colour(k)}`, cx: x, cy: y, r: 4 }));
        }
      });
      // A hit target the full height of the band, behind the marks.
      g.prepend(svg("rect", { class: "chart-hit", x: x - band / 2, y: m.top, width: band, height: ih }));
      const on = () => showTip(g, i, spec, x, top);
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
