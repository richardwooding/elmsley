// Draws a View. Parts are kept by ID between views and updated in place, so
// a field being typed in keeps its focus and text when a new view arrives.

import { mountChart } from "./chart";
import type { ClientMsg, Direction, NavItem, PartView, View } from "./protocol";
import { applyAccent } from "./accent";
import { setStackTheme, themeControl } from "./theme";
import { confirmDanger, el } from "./ui";

type Send = (m: ClientMsg) => void;

interface Mounted {
  kind: string;
  fieldKey: string; // field type and options: a change rebuilds the control
  wrap: HTMLElement;
  update(p: PartView): void;
}

export class Renderer {
  private readonly stackName = el("span", { class: "stack-name" });
  private readonly nav = el("nav", { class: "nav", "aria-label": "Cards" });
  // On small screens the cards are in a menu instead of across the top bar.
  private readonly menuList = el("nav", { class: "nav-menu-list", "aria-label": "Cards" });
  private readonly menu = el("details", { class: "nav-menu" }, el("summary", { class: "btn" }, "Cards"), this.menuList);
  private readonly title = el("h1", { class: "title" });
  private readonly position = el("span", { class: "position" });
  private readonly dirty = el("span", { class: "pill", hidden: "" }, "Unsaved changes");
  private readonly actions = el("div", { class: "actions" });
  readonly grid = el("section", { class: "grid" });
  readonly toolbar = el("div", { class: "topbar-actions" });
  readonly side = el("aside", { class: "inspector", hidden: "", "aria-label": "Inspector" });
  private readonly empty = el("div", { class: "empty", hidden: "" });
  private readonly status = el("div", { class: "status", role: "status", hidden: "" });
  private readonly previewBanner = el(
    "div",
    { class: "preview-banner", role: "status", hidden: "" },
    el("span", { class: "preview-dot", "aria-hidden": "true" }),
    "AI preview · not saved yet",
  );
  private readonly main = el("main", { class: "main", id: "main", tabindex: "-1" });
  // Announces moving to another card or record to screen readers.
  private readonly announcer = el("div", { class: "sr-only", role: "status", "aria-live": "polite" });
  private location = "";

  private scope = "";
  private parts = new Map<string, Mounted>();
  view: View | null = null;
  /** In edit mode hidden parts are shown, faded, so they can be edited. */
  editMode = false;
  /** Called after every render, for the editor to decorate parts. */
  onRendered: ((v: View) => void) | null = null;

  constructor(root: HTMLElement, private readonly send: Send) {
    this.main.append(
      this.previewBanner,
      el("section", { class: "card-head" }, el("div", { class: "heading" }, this.title, this.position, this.dirty), this.actions),
      this.empty,
      this.grid,
    );
    // Until the first view arrives, a skeleton of a card.
    this.grid.classList.add("loading");
    this.grid.setAttribute("aria-busy", "true");
    this.grid.append(
      ...[
        [1, 1, 12, 1],
        [2, 1, 8, 4],
        [2, 9, 4, 4],
        [6, 1, 4, 1],
        [6, 5, 4, 1],
      ].map(([row, col, span, height]) => {
        const b = el("div", { class: "skeleton", "aria-hidden": "true" });
        b.style.gridColumn = `${col} / span ${span}`;
        b.style.gridRow = `${row} / span ${height}`;
        return b;
      }),
    );
    root.append(
      el("a", { class: "skip-link", href: "#main" }, "Skip to card"),
      el("header", { class: "topbar" }, el("div", { class: "brand" }, el("img", { class: "logo", src: "logo.svg", alt: "", width: "22", height: "22" }), this.stackName), this.nav, this.menu, this.toolbar, themeControl()),
      this.status,
      el(
        "div",
        { class: "layout" },
        this.main,
        this.side,
      ),
      this.announcer,
    );
  }

  /** setConnected shows whether the server is reachable: while it isn't,
   *  the card and inspector can't be used and a banner says why. */
  setConnected(connected: boolean): void {
    this.main.inert = !connected;
    this.side.inert = !connected;
    document.body.classList.toggle("disconnected", !connected);
    this.setStatus(connected ? "" : "Connection lost. Reconnecting… The card will come back as it was.");
  }

  /** setPreview shows the AI's working copy instead of the stack: the card
   *  and the way to other cards can't be used, and a banner says so. */
  setPreview(on: boolean): void {
    this.previewBanner.hidden = !on;
    this.grid.inert = on;
    this.actions.inert = on;
    this.nav.inert = on;
    this.menu.inert = on;
    document.body.classList.toggle("previewing", on);
  }

  setStatus(text: string): void {
    this.status.textContent = text;
    this.status.hidden = text === "";
  }

  render(v: View): void {
    this.view = v;
    document.title = `${v.title} · ${v.stack}`;
    this.stackName.textContent = v.stack;
    applyAccent(v.theme?.accent);
    setStackTheme(v.theme?.mode ?? "system");
    this.renderNav(v.nav ?? []);
    this.title.textContent = v.title;
    this.position.textContent = this.positionText(v);
    const location = `${v.kind}:${v.card ?? v.background}:${v.position}`;
    if (location !== this.location) {
      if (this.location) this.announcer.textContent = [v.title, this.positionText(v)].filter(Boolean).join(", ");
      this.location = location;
    }
    this.dirty.hidden = !v.dirty;
    this.renderActions(v);

    this.empty.hidden = !v.none;
    // A background's parts are about a record; with none, only the editor shows them.
    this.grid.hidden = !!v.none && !this.editMode;
    if (v.none) {
      // A background with no records: say so, and offer the way forward.
      const add = el("button", { type: "button", class: "btn btn-primary" }, "New record");
      add.addEventListener("click", () => this.send({ type: "new" }));
      this.empty.replaceChildren(el("p", {}, `There are no ${v.title} records yet.`), add);
    } else {
      this.empty.replaceChildren();
    }

    // Parts belong to one card or background; moving elsewhere starts afresh.
    const scope = `${v.kind}:${v.background ?? ""}:${v.kind === "card" ? v.title : ""}`;
    if (scope !== this.scope) {
      this.scope = scope;
      this.parts.clear();
      this.grid.replaceChildren();
      this.grid.classList.remove("loading");
      this.grid.removeAttribute("aria-busy");
    }
    this.grid.style.setProperty("--columns", String(v.columns));

    // Browsing, a row only hidden parts use collapses (edit mode shows them).
    const row = this.editMode ? (r: number) => r : compactRows(v.parts ?? []);
    // On a phone parts stack, except a row of buttons, which stays a row (#59).
    const phone = this.editMode ? new Map<string, PhonePlace>() : phoneLayout(v.parts ?? [], v.columns);
    const seen = new Set<string>();
    for (const p of v.parts ?? []) {
      seen.add(p.id);
      const key = p.kind + JSON.stringify(p.field ?? null);
      let m = this.parts.get(p.id);
      if (!m || m.kind !== p.kind || m.fieldKey !== key) {
        const fresh = this.mount(p, key);
        if (m) m.wrap.replaceWith(fresh.wrap);
        else this.grid.append(fresh.wrap);
        this.parts.set(p.id, fresh);
        m = fresh;
      }
      m.wrap.style.gridColumn = `${p.col} / span ${p.span}`;
      m.wrap.style.gridRow = `${row(p.row)} / span ${p.height}`;
      m.wrap.hidden = !p.visible && !this.editMode;
      m.wrap.classList.toggle("part-hidden", !p.visible);
      const place = phone.get(p.id);
      if (place) m.wrap.style.setProperty("--phone-row", String(place.row));
      else m.wrap.style.removeProperty("--phone-row");
      if (place?.col) m.wrap.style.setProperty("--phone-col", place.col);
      else m.wrap.style.removeProperty("--phone-col");
      m.wrap.classList.toggle("part-inrow", !!place?.col);
      m.update(p);
    }
    for (const [id, m] of this.parts) {
      if (!seen.has(id)) {
        m.wrap.remove();
        this.parts.delete(id);
      }
    }
    this.onRendered?.(v);
  }

  /** The element drawing a part, by ID. */
  element(id: string): HTMLElement | undefined {
    return this.parts.get(id)?.wrap;
  }

  private positionText(v: View): string {
    if (v.none) return "";
    if (v.new) return "New record";
    return `${v.position} of ${v.count}`;
  }

  private renderNav(items: NavItem[]): void {
    const buttons = () =>
      items.map((item) => {
        const b = el("button", { type: "button", class: "nav-item" }, item.name);
        if (item.current) b.setAttribute("aria-current", "page");
        b.addEventListener("click", () => {
          this.menu.open = false;
          this.send({ type: "go", card: item.id });
        });
        return b;
      });
    this.nav.replaceChildren(...buttons());
    this.menuList.replaceChildren(...buttons());
  }

  private renderActions(v: View): void {
    const go = (dir: Direction, label: string, glyph: string) => {
      const b = el("button", { type: "button", class: "btn btn-icon", title: label, "aria-label": label }, glyph);
      b.disabled = v.count < 2 && !v.new;
      b.addEventListener("click", () => this.send({ type: "go", dir }));
      return b;
    };
    const action = (type: "save" | "revert" | "new" | "delete", label: string, cls = "btn") => {
      const b = el("button", { type: "button", class: cls }, label);
      b.addEventListener("click", async () => {
        if (type === "delete" && !(await confirmDanger("Delete this record?", `It is removed for everyone, and this can't be undone.`, "Delete record"))) return;
        this.send({ type });
      });
      return b;
    };

    const buttons: HTMLElement[] = [
      el("div", { class: "btn-group" }, go("first", "First", "⇤"), go("previous", "Previous", "←"), go("next", "Next", "→"), go("last", "Last", "⇥")),
    ];
    if (v.kind === "record") {
      const del = action("delete", "Delete", "btn btn-danger");
      del.toggleAttribute("disabled", !!v.none || !!v.new);
      const revert = action("revert", "Revert");
      revert.toggleAttribute("disabled", !v.dirty);
      const save = action("save", "Save", "btn btn-primary");
      save.toggleAttribute("disabled", !v.dirty && !v.new);
      buttons.push(action("new", "New"), del, revert, save);
    }
    this.actions.replaceChildren(...buttons);
  }

  private mount(p: PartView, fieldKey: string): Mounted {
    const wrap = el("div", { class: `part part-${p.kind}`, "data-part": p.id });
    switch (p.kind) {
      case "field":
        return this.mountField(p, wrap, fieldKey);
      case "button":
        return this.mountButton(p, wrap, fieldKey);
      case "table":
        return this.mountTable(p, wrap, fieldKey);
      case "text":
        return this.mountText(p, wrap, fieldKey);
      case "image":
        return this.mountImage(p, wrap, fieldKey);
      case "chart":
        return { kind: p.kind, fieldKey, wrap, update: mountChart(wrap) };
      case "embed":
        return this.mountEmbed(p, wrap, fieldKey);
      case "audio":
      case "video":
        return this.mountMedia(p, wrap, fieldKey);
    }
    wrap.append(el("div", { class: "placeholder" }, `${p.kind} parts are not available yet`));
    return { kind: p.kind, fieldKey, wrap, update: () => {} };
  }

  private mountField(p: PartView, wrap: HTMLElement, fieldKey: string): Mounted {
    const id = `part-${p.id}`;
    const label = el("label", { class: "field-label", for: id });
    const f = p.field;
    let control: HTMLInputElement | HTMLTextAreaElement | HTMLSelectElement;
    if (f?.type === "boolean") {
      control = el("input", { type: "checkbox", id, class: "checkbox" });
    } else if (f?.enum) {
      control = el("select", { id, class: "input" }, el("option", { value: "" }, "—"), ...f.enum.map((o) => el("option", { value: o }, o)));
    } else if (f?.multiline) {
      control = el("textarea", { id, class: "input textarea" });
    } else {
      control = el("input", { type: f?.type === "date" ? "date" : "text", id, class: "input" });
      if (f?.type === "number") control.setAttribute("inputmode", "decimal");
    }
    control.addEventListener("change", () => {
      const value = control instanceof HTMLInputElement && control.type === "checkbox" ? control.checked : control.value;
      this.send({ type: "change", part: p.id, value });
    });
    if (f?.type === "boolean") {
      wrap.classList.add("part-check");
      label.append(control, el("span", {}));
      wrap.append(label);
    } else {
      wrap.append(label, control);
    }
    const text = f?.type === "boolean" ? (label.lastChild as HTMLElement) : label;

    return {
      kind: p.kind,
      fieldKey,
      wrap,
      update: (p) => {
        text.textContent = p.label || p.id;
        control.disabled = !p.enabled;
        control.required = !!p.field?.required;
        // Never overwrite what the user is typing.
        if (document.activeElement === control) return;
        if (control instanceof HTMLInputElement && control.type === "checkbox") {
          control.checked = p.value === true;
        } else {
          control.value = display(p.value);
        }
      },
    };
  }

  private mountButton(p: PartView, wrap: HTMLElement, fieldKey: string): Mounted {
    const b = el("button", { type: "button", class: "btn part-btn" });
    b.addEventListener("click", () => this.send({ type: "click", part: p.id }));
    wrap.append(b);
    return {
      kind: p.kind,
      fieldKey,
      wrap,
      update: (p) => {
        b.textContent = p.label || p.id;
        b.disabled = !p.enabled;
        // tone: default | primary (accent fill) | danger (red fill, for what can't be undone).
        const tone = p.props?.tone;
        b.className = `btn part-btn${tone === "primary" ? " btn-primary" : tone === "danger" ? " btn-danger-fill" : ""}`;
      },
    };
  }

  private mountTable(p: PartView, wrap: HTMLElement, fieldKey: string): Mounted {
    const caption = el("div", { class: "table-caption", id: `caption-${p.id}` });
    const scroller = el("div", { class: "table-scroll" });
    wrap.append(caption, scroller);
    // Rebuild only when what the table shows changes, so a focused row keeps focus.
    let key = "";
    // Sorting is the browser's own: by one column, ascending or descending.
    let sortBy = "";
    let sortDir: "ascending" | "descending" = "ascending";
    let last: PartView = p;
    const update = (p: PartView) => {
        last = p;
        const k = JSON.stringify([p.label, p.value, p.columns, p.rowClicks, sortBy, sortDir]);
        if (k === key) return;
        key = k;
        caption.textContent = p.label;
        caption.hidden = !p.label;
        const rows = Array.isArray(p.value) ? (p.value as unknown[]) : [];
        const cols = p.columns ?? [];
        if (rows.length === 0) {
          scroller.replaceChildren(el("div", { class: "table-empty" }, emptyText(p.label, "rows")));
          return;
        }
        // Right-align numeric columns, judged by the first row with a value.
        const numeric = new Set(
          cols.filter((c) => {
            const first = rows.map((r) => (r && typeof r === "object" ? (r as Record<string, unknown>)[c] : null)).find((v) => v != null);
            return typeof first === "number";
          }),
        );
        const recs = rows.map((r) => (r && typeof r === "object" && !Array.isArray(r) ? (r as Record<string, unknown>) : {}));
        // Rows keep their place in the value, which a row click reports.
        const order = recs.map((_, i) => i);
        if (sortBy && cols.includes(sortBy)) {
          order.sort((a, b) => compareCells(recs[a][sortBy], recs[b][sortBy]) * (sortDir === "ascending" ? 1 : -1) || a - b);
        }
        const header = (c: string) => {
          const sorted = c === sortBy;
          const th = el("th", { scope: "col", class: numeric.has(c) ? "num" : "", "aria-sort": sorted ? sortDir : "none" });
          const b = el("button", { type: "button", class: "sort", title: `Sort by ${humanize(c)}` }, humanize(c), el("span", { class: "sort-mark", "aria-hidden": "true" }, sorted ? (sortDir === "ascending" ? "▲" : "▼") : ""));
          b.addEventListener("click", () => {
            sortDir = sorted && sortDir === "ascending" ? "descending" : "ascending";
            sortBy = c;
            update(last);
            scroller.querySelector<HTMLButtonElement>(`th:nth-child(${cols.indexOf(c) + 1}) .sort`)?.focus();
          });
          th.append(b);
          return th;
        };
        scroller.replaceChildren(
          el(
            "table",
            p.label ? { class: "table", "aria-labelledby": `caption-${p.id}` } : { class: "table" },
            el("thead", {}, el("tr", {}, ...cols.map(header))),
            el(
              "tbody",
              {},
              ...order.map((i) => {
                const rec = recs[i];
                const tr = el(
                  "tr",
                  {},
                  ...cols.map((c) => {
                    const text = display(rec[c]);
                    if (numeric.has(c)) return el("td", { class: "num" }, text);
                    // Long text wraps to a few lines; the whole of it is on hover.
                    return el("td", text.length > 24 ? { title: text } : {}, el("span", { class: "cell" }, text));
                  }),
                );
                if (p.rowClicks) {
                  // Clicking a row, or Enter on a focused one, sends the table "click" with that row.
                  tr.className = "row-click";
                  tr.tabIndex = 0;
                  const click = () => this.send({ type: "click", part: p.id, row: i });
                  tr.addEventListener("click", click);
                  tr.addEventListener("keydown", (e) => {
                    if (e.key === "Enter" || e.key === " ") {
                      e.preventDefault();
                      e.stopPropagation();
                      click();
                    }
                  });
                }
                return tr;
              }),
            ),
          ),
        );
    };
    return { kind: p.kind, fieldKey, wrap, update };
  }

  private mountText(p: PartView, wrap: HTMLElement, fieldKey: string): Mounted {
    const t = el("p", { class: "text" });
    wrap.append(t);
    return {
      kind: p.kind,
      fieldKey,
      wrap,
      update: (p) => {
        const words = p.value == null || p.value === "" ? p.label : display(p.value);
        // style: body (default) | heading | note; align: left (default) | center | right;
        // tone: default | info | success | warning | danger, shown as a banner.
        const prop = (k: string, values: string[]) => (values.includes(p.props?.[k] as string) ? (p.props![k] as string) : values[0]);
        const tone = prop("tone", ["default", "info", "success", "warning", "danger"]);
        if (tone === "default") {
          t.textContent = words;
        } else {
          // The tone is told by an icon and, for screen readers, a word: never by colour alone.
          t.replaceChildren(
            el("span", { class: "tone-icon", "aria-hidden": "true" }, TONE_ICONS[tone]),
            el("span", { class: "sr-only" }, `${TONE_WORDS[tone]}: `),
            el("span", {}, words),
          );
        }
        t.className = `text text-${prop("style", ["body", "heading", "note"])} text-align-${prop("align", ["left", "center", "right"])}${tone === "default" ? "" : ` text-tone text-tone-${tone}`}`;
        wrap.classList.toggle("part-tall", p.height > 1);
      },
    };
  }

  /** mountMedia draws an audio or video part: the browser's own controls,
   *  never playing by itself; a video's poster and captions. */
  private mountMedia(p: PartView, wrap: HTMLElement, fieldKey: string): Mounted {
    const video = p.kind === "video";
    const caption = el("div", { class: "table-caption" });
    const media = video ? el("video", { class: "media", controls: "", playsinline: "", preload: "metadata" }) : el("audio", { class: "media", controls: "", preload: "metadata" });
    const empty = el("div", { class: "placeholder" }, video ? "No video yet" : "No audio yet");
    const broken = el("div", { class: "placeholder placeholder-error", hidden: "" });
    let shown = "";
    media.addEventListener("error", () => {
      if (!shown) return;
      media.hidden = true;
      broken.hidden = false;
    });
    media.addEventListener("loadedmetadata", () => {
      media.hidden = false;
      broken.hidden = true;
    });
    wrap.append(caption, media, empty, broken);
    return {
      kind: p.kind,
      fieldKey,
      wrap,
      update: (p) => {
        caption.textContent = p.label;
        caption.hidden = !p.label;
        media.setAttribute("aria-label", p.label || (video ? "Video" : "Audio"));
        broken.textContent = video ? "This video could not be loaded" : "This audio could not be loaded";
        const src = assetURL(typeof p.value === "string" && p.value !== "" ? p.value : p.props?.src);
        const poster = video ? assetURL(p.props?.poster) : "";
        const captions = video ? assetURL(p.props?.captions) : "";
        empty.hidden = src !== "";
        const key = [src, poster, captions].join("|");
        if (key === shown) return;
        shown = key;
        broken.hidden = true;
        media.hidden = src === "";
        if (poster) media.setAttribute("poster", poster);
        else media.removeAttribute("poster");
        media.replaceChildren();
        if (captions) media.append(el("track", { kind: "captions", src: captions, label: "Captions", srclang: document.documentElement.lang || "en", default: "" }));
        if (src) media.setAttribute("src", src);
        else media.removeAttribute("src");
        media.load();
        if (!src) shown = "";
      },
    };
  }

  private mountEmbed(p: PartView, wrap: HTMLElement, fieldKey: string): Mounted {
    // No allow-same-origin: the embedded page cannot reach this one.
    const frame = el("iframe", { class: "embed", sandbox: "allow-scripts allow-forms allow-popups", referrerpolicy: "no-referrer", loading: "lazy" });
    const empty = el("div", { class: "placeholder" }, "Nothing to show yet");
    wrap.append(frame, empty);
    return {
      kind: p.kind,
      fieldKey,
      wrap,
      update: (p) => {
        const url = embedURL(p);
        frame.title = p.label || "Embedded page";
        frame.hidden = url === "";
        empty.hidden = url !== "";
        if (url && frame.getAttribute("src") !== url) frame.src = url;
      },
    };
  }

  private mountImage(p: PartView, wrap: HTMLElement, fieldKey: string): Mounted {
    const img = el("img", { class: "image", alt: "", hidden: "" });
    const empty = el("div", { class: "placeholder" }, "No image yet");
    const broken = el("div", { class: "placeholder placeholder-error", role: "img", hidden: "" });
    let shown = "";
    img.addEventListener("load", () => {
      img.hidden = false;
      broken.hidden = true;
    });
    img.addEventListener("error", () => {
      if (!shown) return;
      img.hidden = true;
      broken.hidden = false;
    });
    wrap.append(img, empty, broken);
    return {
      kind: p.kind,
      fieldKey,
      wrap,
      update: (p) => {
        const alt = typeof p.props?.alt === "string" && p.props.alt ? p.props.alt : p.label;
        img.alt = alt;
        broken.textContent = "This image could not be loaded";
        broken.setAttribute("aria-label", `${alt}: could not be loaded`);
        img.className = `image image-${p.props?.fit === "cover" ? "cover" : "contain"}`;
        const src = imageURL(p);
        empty.hidden = src !== "";
        if (src === shown) return;
        shown = src;
        broken.hidden = true;
        if (src) {
          img.hidden = false;
          img.src = src;
        } else {
          img.hidden = true;
          img.removeAttribute("src");
        }
      },
    };
  }
}

const TONE_ICONS: Record<string, string> = { info: "i", success: "✓", warning: "!", danger: "✕" };
const TONE_WORDS: Record<string, string> = { info: "Note", success: "Done", warning: "Warning", danger: "Problem" };

/** imageURL returns what an image part shows: its value if a script set
 *  one, or else its src setting. Only https:, inline images and the stack's
 *  own assets; never script URLs. */
export function imageURL(p: PartView): string {
  const v = typeof p.value === "string" && p.value !== "" ? p.value : p.props?.src;
  if (typeof v === "string" && /^data:image\//i.test(v)) return v;
  return assetURL(v);
}

/** assetURL is where a file setting points: an https: address, or one of
 *  the stack's assets; anything else (script URLs among them) is "". */
export function assetURL(v: unknown): string {
  if (typeof v !== "string") return "";
  if (/^https:/i.test(v)) return v;
  if (/^assets\/[^?#]+$/.test(v) && !v.split("/").includes("..")) return "/" + v.split("/").map(encodeURIComponent).join("/");
  return "";
}

/** embedURL returns the address an embed part shows: its value, or else its url setting; http(s) only. */
export function embedURL(p: PartView): string {
  const v = typeof p.value === "string" && p.value !== "" ? p.value : p.props?.url;
  return typeof v === "string" && /^https?:\/\//i.test(v) ? v : "";
}

/** display turns a value into text for a cell or input. */
export function display(v: unknown): string {
  if (v == null) return "";
  if (typeof v === "string") return v;
  if (typeof v === "number" || typeof v === "boolean") return String(v);
  // Lists and records read as text, not JSON: "a, b" and "name: Ada, age: 36".
  if (Array.isArray(v)) return v.map(display).join(", ");
  if (typeof v === "object")
    return Object.entries(v as Record<string, unknown>)
      .map(([k, x]) => `${k}: ${display(x)}`)
      .join(", ");
  return String(v);
}

/** emptyText says a table or chart has nothing to show, naming what is
 *  missing from its label: "Pending refunds" gives "No pending refunds". */
export function emptyText(label: string, what: string): string {
  const l = label.trim();
  return l ? `No ${l.charAt(0).toLowerCase()}${l.slice(1)}` : `No ${what} to show`;
}

/** compareCells orders two table values: numbers by value, text naturally
 *  ("item 2" before "item 10"), and empty values last. */
export function compareCells(a: unknown, b: unknown): number {
  const empty = (v: unknown) => v == null || v === "";
  if (empty(a) || empty(b)) return empty(a) === empty(b) ? 0 : empty(a) ? 1 : -1;
  if (typeof a === "number" && typeof b === "number") return a - b;
  return display(a).localeCompare(display(b), undefined, { numeric: true, sensitivity: "base" });
}

/** humanize turns a field name like customerEmail into "Customer email". */
export function humanize(name: string): string {
  const words = name.replace(/_/g, " ").replace(/([a-z0-9])([A-Z])/g, "$1 $2").toLowerCase();
  return words.charAt(0).toUpperCase() + words.slice(1);
}

/** compactRows maps grid rows to rows with those that only hidden parts
 *  use taken out, so hidden parts leave no gap. Rows no part uses stay, as
 *  an author's spacing. */
export function compactRows(parts: PartView[]): (row: number) => number {
  const visible = new Set<number>();
  const hidden = new Set<number>();
  for (const p of parts) {
    for (let r = p.row; r < p.row + p.height; r++) (p.visible ? visible : hidden).add(r);
  }
  const dropped = [...hidden].filter((r) => !visible.has(r));
  return (row) => row - dropped.filter((r) => r < row).length;
}

/** Where a part goes on a phone: its row there and, for a button sharing a
 *  row with others, its columns. */
export interface PhonePlace {
  row: number;
  col?: string;
}

/** phoneLayout places a card's visible parts on a phone, in their order: one
 *  per row, except that a grid row of two to five one-row buttons stays a row,
 *  stretched to the full width in the same proportions. Buttons with long
 *  labels go two to a row instead, so no word has to break. */
export function phoneLayout(parts: PartView[], columns: number): Map<string, PhonePlace> {
  const visible = parts.filter((p) => p.visible);
  const byRow = new Map<number, PartView[]>();
  for (const p of visible) byRow.set(p.row, [...(byRow.get(p.row) ?? []), p]);
  const grouped = new Set<number>();
  for (const [r, ps] of byRow) {
    if (ps.length >= 2 && ps.length <= 5 && ps.every((p) => p.kind === "button" && p.height === 1)) grouped.add(r);
  }
  const out = new Map<string, PhonePlace>();
  let next = 0;
  for (const p of visible) {
    if (!grouped.has(p.row)) {
      out.set(p.id, { row: ++next });
      continue;
    }
    if (out.has(p.id)) continue;
    const ps = byRow.get(p.row)!.slice().sort((a, b) => a.col - b.col);
    if (ps.length > 2 && Math.max(...ps.map((q) => (q.label || q.id).length)) > LONG_LABEL) {
      // Two to a row, equal widths.
      const half = Math.floor(columns / 2);
      ps.forEach((q, i) => {
        const start = i % 2 === 0 ? 1 : half + 1;
        out.set(q.id, { row: next + 1 + Math.floor(i / 2), col: `${start} / ${i % 2 === 0 ? half + 1 : columns + 1}` });
      });
      next += Math.ceil(ps.length / 2);
      continue;
    }
    const first = ps[0].col;
    const width = Math.max(...ps.map((q) => q.col + q.span)) - first;
    const at = (c: number) => Math.round(((c - first) * columns) / width) + 1;
    next++;
    for (const q of ps) out.set(q.id, { row: next, col: `${at(q.col)} / ${at(q.col + q.span)}` });
  }
  return out;
}

/** LONG_LABEL is the longest label (in characters) that fits a button a
 *  third of a phone's width or less. */
const LONG_LABEL = 8;
