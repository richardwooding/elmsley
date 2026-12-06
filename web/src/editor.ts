// Edit mode: move and resize parts on the grid, change them in the
// inspector, add parts and cards, and edit scripts. Every change is an edit
// operation sent to the server, which validates it, saves it to the stack's
// files and sends everyone a fresh view.

import { type Mark, renderCode } from "./highlight";
import type { AIResult, ClientMsg, EmailTemplate, FieldInfo, Diagnostic, EditOp, EditorState, Outcome, PartChanges, PartView, Proposal, Usage, View } from "./protocol";
import type { Renderer } from "./render";
import { confirmDanger, dialog, el, toast } from "./ui";

type Send = (m: ClientMsg) => void;

const PART_KINDS = ["field", "button", "table", "text", "image", "chart", "embed", "audio", "video"];

/** The asset kinds by file extension, as the server serves them
 *  (stack.AssetKind), with their upload limits in MB. */
const ASSET_KINDS: Record<string, { exts: string[]; max: number }> = {
  image: { exts: [".png", ".jpg", ".jpeg", ".gif", ".webp", ".svg"], max: 5 },
  audio: { exts: [".mp3", ".m4a", ".ogg", ".wav"], max: 25 },
  video: { exts: [".mp4", ".webm"], max: 25 },
  captions: { exts: [".vtt"], max: 1 },
};

function assetKind(name: string): string {
  const ext = name.slice(name.lastIndexOf(".")).toLowerCase();
  return Object.keys(ASSET_KINDS).find((k) => ASSET_KINDS[k].exts.includes(ext)) ?? "";
}
const FIELD_TYPES: FieldInfo["type"][] = ["text", "number", "boolean", "date"];

export class Editor {
  private state: EditorState = { available: false, ai: false, editing: false };
  /** The platform chosen for Export as app, and whether an export is under way. */
  private exportPlatform = "";
  private exporting = false;
  private selected: string | null = null;
  private diagnostics: Diagnostic[] = [];
  private pendingScript: ((s: { path: string; text: string }) => void) | null = null;
  private openScript: ScriptEditor | null = null;
  private inspectorKey = ""; // what the inspector last showed, to skip needless rebuilds
  private inspectorFor = ""; // which part or card it is about
  private openField = ""; // "background.field" open in the inspector, kept across rebuilds
  private afterOwnEdit = false; // set from this tab's edit until the next view is drawn
  private renamedFields = new Map<string, string>(); // "background.old" → new name, renamed by this tab
  private drafts = new Map<string, string>(); // values entered but not yet submitted, by control
  private undoLabel = ""; // what undo would undo; "" for nothing
  private redoLabel = "";

  // The AI panel's state lives here, as the inspector is rebuilt often.
  private aiDraft = "";
  private aiRunning = false;
  /** While the AI works (and its proposal is reviewed) the canvas shows its
   *  working copy; the stack's own latest view waits in realView. */
  private previewing = false;
  private realView: View | null = null;
  private justBuilt: string[] = [];
  private aiSteps: { text: string; note: boolean }[] = []; // steps, and the agent's notes between them
  private aiNoteEl: HTMLElement | null = null; // the note being written, updated in place
  private aiProposal: Proposal | null = null;
  // An image part waiting for the picture uploaded for it.
  private uploadFor: { op: EditOp; props: Record<string, unknown>; key: string } | null = null;

  constructor(
    private readonly r: Renderer,
    private readonly send: Send,
  ) {
    r.onRendered = (v) => this.afterRender(v);
    document.addEventListener("keydown", (e) => this.onKey(e));
  }

  get editing(): boolean {
    return this.state.editing;
  }

  setState(st: EditorState): void {
    const wasEditing = this.state.editing;
    this.state = st;
    document.body.classList.toggle("edit-mode", st.editing);
    this.r.editMode = st.editing;
    this.r.side.hidden = !st.editing;
    if (!st.editing) {
      this.selected = null;
      this.diagnostics = [];
    }
    this.renderToolbar();
    if (wasEditing !== st.editing && this.r.view) this.r.render(this.r.view);
  }

  onEdited(o: Outcome): void {
    if (o.result.asset && this.uploadFor) {
      // Show the picture just uploaded in the part it was uploaded for.
      const { op, props, key } = this.uploadFor;
      this.uploadFor = null;
      this.edit({ ...op, op: "updatePart", set: { props: { ...props, [key]: o.result.asset } } });
    }
    this.diagnostics = o.diagnostics ?? [];
    // Select a part the edit made or renamed, but don't take back a part
    // deselected while the edit was on its way.
    if (o.result.part && (this.selected !== null || !(this.r.view?.parts ?? []).some((p) => p.id === o.result.part))) this.selected = o.result.part;
    if (o.reloadError) toast(`Saved, but not running until fixed: ${o.reloadError}`, "error");
    if (o.undid) toast(`Undid: ${o.undid}`);
    if (o.redid) toast(`Redid: ${o.redid}`);
    this.undoLabel = o.undo ?? "";
    this.redoLabel = o.redo ?? "";
    this.renderToolbar();
    this.inspectorKey = ""; // rebuild
    this.afterOwnEdit = true;
    this.openScript?.showDiagnostics(this.diagnostics);
    const iv = this.inspectorView();
    if (iv) this.renderInspector(iv);
  }

  onAIStep(message: string): void {
    this.aiSteps.push({ text: message, note: false });
    this.refreshInspector();
  }

  /** onAIText adds to the agent's current note, as it writes it. */
  onAIText(text: string): void {
    const last = this.aiSteps[this.aiSteps.length - 1];
    if (last?.note) {
      last.text += text;
      // Update in place: rebuilding the panel on every piece would take focus from Stop.
      if (this.aiNoteEl?.isConnected) {
        this.aiNoteEl.textContent = last.text;
        return;
      }
    } else {
      this.aiSteps.push({ text, note: true });
    }
    this.aiNoteEl = null;
    this.refreshInspector();
  }

  onAIProposal(p: Proposal | null): void {
    this.aiRunning = false;
    this.aiProposal = p;
    if (p) this.aiSteps = [];
    // The preview stays up while a proposal is reviewed, and ends with it.
    if (!p) this.endPreview();
    this.refreshInspector();
  }

  /** onAIPreview shows the AI's working copy after one of its edits, with
   *  the parts it just touched highlighted. */
  onAIPreview(view: View, changed: string[]): void {
    if (!this.previewing) {
      this.previewing = true;
      this.realView = this.r.view;
      this.r.setPreview(true);
    }
    this.justBuilt = changed;
    this.r.render(view);
  }

  /** holdView keeps the stack's own view while the preview is up, and says
   *  whether it did. */
  holdView(v: View): boolean {
    if (!this.previewing) return false;
    this.realView = v;
    return true;
  }

  /** endPreview goes back to the stack itself. */
  endPreview(): void {
    if (!this.previewing) return;
    this.previewing = false;
    this.justBuilt = [];
    this.r.setPreview(false);
    if (this.realView) this.r.render(this.realView);
    this.realView = null;
  }

  /** inspectorView is what the inspector describes: the stack, never the preview. */
  private inspectorView(): View | null {
    return this.previewing ? this.realView : this.r.view;
  }

  onAIResult(r: AIResult): void {
    this.openScript?.showAIResult(r);
  }

  /** onError ends anything waiting on the server, such as an AI run. */
  /** upload sends a picture file as an addAsset edit; when it is saved,
   *  the image part then shows it. */
  private upload(file: File, p: PartView, key = "src"): void {
    const max = (ASSET_KINDS[assetKind(file.name)]?.max ?? 5) << 20;
    if (file.size > max) {
      toast(`${file.name} is ${(file.size / (1 << 20)).toFixed(1)} MB; the most is ${max >> 20} MB. Larger files can go in the stack's assets/ folder directly.`, "error");
      return;
    }
    const reader = new FileReader();
    reader.addEventListener("load", () => {
      const url = String(reader.result);
      this.uploadFor = { op: { ...this.owner(p), part: p.id }, props: { ...p.props }, key };
      this.edit({ op: "addAsset", name: file.name, data: url.slice(url.indexOf(",") + 1) });
    });
    reader.addEventListener("error", () => toast(`Could not read ${file.name}`, "error"));
    reader.readAsDataURL(file);
  }

  onError(): void {
    if (this.exporting) {
      this.exporting = false;
      this.refreshInspector();
    }
    if (this.aiRunning) {
      this.aiRunning = false;
      this.endPreview();
      this.refreshInspector();
    }
    this.openScript?.showAIResult(null);
  }

  private refreshInspector(): void {
    this.inspectorKey = "";
    this.inspectorFor = "";
    const v = this.inspectorView();
    if (v && this.state.editing) this.renderInspector(v);
  }

  onScript(s: { path: string; text: string }): void {
    this.pendingScript?.(s);
    this.pendingScript = null;
  }

  private edit(op: EditOp): void {
    this.send({ type: "edit", op });
  }

  // -------------------------------------------------------------------------
  // Toolbar

  private renderToolbar(): void {
    const st = this.state;
    if (!st.available) {
      this.r.toolbar.replaceChildren();
      return;
    }
    let button: HTMLButtonElement;
    if (st.editing) {
      const mod = /Mac|iPhone|iPad/.test(navigator.platform) ? "⌘" : "Ctrl+";
      const history = (type: "undo" | "redo", label: string, keys: string) => {
        const name = type === "undo" ? "Undo" : "Redo";
        const b = el("button", { type: "button", class: "btn", title: label ? `${name}: ${label} (${keys})` : `Nothing to ${type}` }, name);
        b.disabled = !label;
        b.addEventListener("click", () => this.send({ type }));
        return b;
      };
      button = el("button", { type: "button", class: "btn btn-primary" }, "Done");
      button.addEventListener("click", () => this.send({ type: "editStop" }));
      this.r.toolbar.replaceChildren(history("undo", this.undoLabel, `${mod}Z`), history("redo", this.redoLabel, `${mod}Shift+Z`), button);
      return;
    } else if (st.by) {
      button = el("button", { type: "button", class: "btn", disabled: "" }, `${st.by} is editing`);
    } else {
      button = el("button", { type: "button", class: "btn" }, "Edit");
      button.addEventListener("click", () => this.send({ type: "editStart" }));
    }
    this.r.toolbar.replaceChildren(button);
  }

  // -------------------------------------------------------------------------
  // Grid

  private afterRender(v: View): void {
    this.renderToolbar();
    const grid = this.r.grid;
    grid.querySelectorAll(".guide").forEach((g) => g.remove());
    if (this.previewing) {
      // The AI's working copy: shown as people will see it, the new parts lit.
      for (const p of v.parts ?? []) this.r.element(p.id)?.querySelector(".edit-overlay")?.remove();
      for (const id of this.justBuilt) {
        const wrap = this.r.element(id);
        if (!wrap) continue;
        wrap.classList.remove("just-built");
        void wrap.offsetWidth; // restart the animation for a part touched again
        wrap.classList.add("just-built");
        // The part and its glow end together; either ending clears it.
        wrap.addEventListener("animationend", () => wrap.classList.remove("just-built"), { once: true });
      }
      this.justBuilt = [];
      return;
    }
    if (!this.state.editing) {
      for (const p of v.parts ?? []) {
        const wrap = this.r.element(p.id);
        wrap?.querySelector(".edit-overlay")?.remove();
        for (const child of wrap?.children ?? []) (child as HTMLElement).inert = false;
      }
      return;
    }
    // Column guides, a few rows past the last part to leave room to drop.
    let rows = 1;
    for (const p of v.parts ?? []) rows = Math.max(rows, p.row + p.height - 1);
    for (let c = 1; c <= v.columns; c++) {
      const g = el("div", { class: "guide", "aria-hidden": "true" });
      g.style.gridColumn = `${c}`;
      g.style.gridRow = `1 / span ${rows + 3}`;
      grid.prepend(g);
    }
    for (const p of v.parts ?? []) {
      const wrap = this.r.element(p.id);
      if (!wrap) continue;
      let overlay = wrap.querySelector<HTMLElement>(".edit-overlay");
      if (!overlay) {
        overlay = this.overlay(p.id);
        wrap.append(overlay);
      }
      overlay.setAttribute("aria-label", `${p.kind} ${p.label ? `"${p.label}"` : p.id}: row ${p.row}, column ${p.col}, ${p.span} wide, ${p.height} high`);
      overlay.setAttribute("aria-pressed", String(p.id === this.selected));
      // The part's own controls are out of reach while editing; Tab moves between parts.
      for (const child of wrap.children) if (child !== overlay) (child as HTMLElement).inert = true;
      wrap.classList.toggle("selected", p.id === this.selected);
    }
    if (this.selected && !(v.parts ?? []).some((p) => p.id === this.selected)) this.selected = null;
    this.renderInspector(v);
    this.afterOwnEdit = false;
  }

  private part(id: string): PartView | undefined {
    return this.r.view?.parts?.find((p) => p.id === id);
  }

  /** owner returns the card or background a part belongs to, for an op. */
  private owner(p: PartView): EditOp {
    const v = this.r.view!;
    return p.owner === "card" ? { card: v.card } : { background: v.background };
  }

  private select(id: string | null): void {
    this.selected = id;
    for (const p of this.r.view?.parts ?? []) {
      const wrap = this.r.element(p.id);
      wrap?.classList.toggle("selected", p.id === id);
      const overlay = wrap?.querySelector<HTMLElement>(".edit-overlay");
      overlay?.setAttribute("aria-pressed", String(p.id === id));
      // A part focused but no longer selected would choose itself again on
      // its next focus event, such as the window coming back to the front.
      if (p.id !== id && overlay && document.activeElement === overlay) overlay.blur();
    }
    const iv = this.inspectorView();
    if (iv) this.renderInspector(iv);
  }

  private update(p: PartView, set: PartChanges): void {
    this.edit({ op: "updatePart", ...this.owner(p), part: p.id, set });
  }

  /** overlay covers a part in edit mode: drag to move, drag the corner to resize. */
  private overlay(id: string): HTMLElement {
    const handle = el("div", { class: "resize-handle", title: "Drag to resize" });
    // Focusable, so parts can be chosen with Tab, then moved and resized with the arrow keys.
    const overlay = el("div", { class: "edit-overlay", tabindex: "0", role: "button" }, handle);
    overlay.addEventListener("focus", () => {
      if (this.selected !== id) this.select(id);
    });
    const drag = (e: PointerEvent, resize: boolean) => {
      const p = this.part(id);
      const v = this.r.view;
      const wrap = this.r.element(id);
      if (!p || !v || !wrap || e.button !== 0) return;
      e.preventDefault(); // no text selection or native drag
      e.stopPropagation();
      // preventDefault also stops focus moving, so focus the part: keyboard
      // shortcuts (arrows, Delete) must not go to an inspector field.
      overlay.focus({ preventScroll: true });
      this.select(id);
      const { stepX, stepY } = this.metrics(v.columns);
      const start = { x: e.clientX, y: e.clientY };
      let next = { row: p.row, col: p.col, span: p.span, height: p.height };
      const target = e.currentTarget as HTMLElement;
      target.setPointerCapture(e.pointerId);
      const move = (ev: PointerEvent) => {
        const dc = Math.round((ev.clientX - start.x) / stepX);
        const dr = Math.round((ev.clientY - start.y) / stepY);
        next = resize
          ? { ...next, span: clamp(p.span + dc, 1, v.columns - p.col + 1), height: Math.max(1, p.height + dr) }
          : { ...next, col: clamp(p.col + dc, 1, v.columns - p.span + 1), row: Math.max(1, p.row + dr) };
        wrap.style.gridColumn = `${next.col} / span ${next.span}`;
        wrap.style.gridRow = `${next.row} / span ${next.height}`;
      };
      const up = () => {
        target.removeEventListener("pointermove", move);
        target.removeEventListener("pointerup", up);
        target.removeEventListener("pointercancel", up);
        const set: PartChanges = {};
        if (next.row !== p.row) set.row = next.row;
        if (next.col !== p.col) set.col = next.col;
        if (next.span !== p.span) set.span = next.span;
        if (next.height !== p.height) set.height = next.height;
        if (Object.keys(set).length > 0) this.update(p, set);
      };
      target.addEventListener("pointermove", move);
      target.addEventListener("pointerup", up);
      target.addEventListener("pointercancel", up);
    };
    overlay.addEventListener("pointerdown", (e) => drag(e, false));
    handle.addEventListener("pointerdown", (e) => drag(e, true));
    overlay.addEventListener("dblclick", () => {
      const p = this.part(id);
      if (p) this.editScript({ ...this.owner(p), part: p.id }, `${p.label || p.id} script`);
    });
    return overlay;
  }

  /** metrics returns the distance between grid columns and rows, in pixels. */
  private metrics(columns: number): { stepX: number; stepY: number } {
    const cs = getComputedStyle(this.r.grid);
    const colGap = parseFloat(cs.columnGap) || 0;
    const rowGap = parseFloat(cs.rowGap) || 0;
    const width = this.r.grid.clientWidth - parseFloat(cs.paddingLeft) - parseFloat(cs.paddingRight);
    const colWidth = (width - colGap * (columns - 1)) / columns;
    // Rows are at least --row tall (taller where text needs it): steps use the minimum.
    const rowHeight = parseFloat(cs.getPropertyValue("--row")) || 52;
    return { stepX: colWidth + colGap, stepY: rowHeight + rowGap };
  }

  private onKey(e: KeyboardEvent): void {
    if (!this.state.editing || document.querySelector("dialog[open]")) return;
    const target = e.target as HTMLElement;
    if (target.closest("input, textarea, select")) return; // their own undo
    const key = e.key.toLowerCase();
    if ((e.metaKey || e.ctrlKey) && !e.altKey && (key === "z" || (key === "y" && e.ctrlKey))) {
      e.preventDefault();
      this.send({ type: key === "y" || e.shiftKey ? "redo" : "undo" });
      return;
    }
    if (!this.selected) return;
    const p = this.part(this.selected);
    const v = this.r.view;
    if (!p || !v) return;
    const moves: Record<string, [number, number]> = { ArrowLeft: [-1, 0], ArrowRight: [1, 0], ArrowUp: [0, -1], ArrowDown: [0, 1] };
    const d = moves[e.key];
    if (d) {
      e.preventDefault();
      e.stopImmediatePropagation(); // not card navigation
      if (e.shiftKey) {
        const span = clamp(p.span + d[0], 1, v.columns - p.col + 1);
        const height = Math.max(1, p.height + d[1]);
        if (span !== p.span || height !== p.height) this.update(p, { span, height });
      } else {
        const col = clamp(p.col + d[0], 1, v.columns - p.span + 1);
        const row = Math.max(1, p.row + d[1]);
        if (col !== p.col || row !== p.row) this.update(p, { col, row });
      }
    } else if (e.key === "Delete" || e.key === "Backspace") {
      e.preventDefault();
      this.deletePart(p);
    } else if (e.key === "Escape") {
      this.select(null);
    }
  }

  private async deletePart(p: PartView): Promise<void> {
    if (await confirmDanger(`Delete ${p.kind} "${p.label || p.id}"?`, `The part${p.hasScript ? " and its script go" : " goes"} from the stack. You can undo this.`, "Delete part")) {
      this.edit({ op: "deletePart", ...this.owner(p), part: p.id });
      this.selected = null;
    }
  }

  // -------------------------------------------------------------------------
  // Inspector

  private renderInspector(v: View): void {
    const side = this.r.side;
    const p = this.selected ? this.part(this.selected) : undefined;
    const about = p ? `part:${p.id}` : `card:${v.card ?? v.background}`;
    const key = JSON.stringify([p ?? null, v.card, v.background, v.title, v.fields, v.backgroundInfo, v.sources, v.mcp, v.emails, v.assets, this.diagnostics]);
    if (key === this.inspectorKey) return;
    // Rebuilding would take focus from a control in use, so other people's
    // changes wait until focus leaves. After this tab's own edit the panel
    // must not go stale (a renamed field would be edited by its old name),
    // so it is rebuilt and focus put back on the control in the same place.
    const active = side.contains(document.activeElement) ? (document.activeElement as HTMLElement) : null;
    if (about === this.inspectorFor && active && !this.afterOwnEdit) return;
    const at = active ? locate(side, active) : null;
    // Text typed but not yet committed (no change event yet), and the
    // selection, move to the new control.
    const typing = active instanceof HTMLInputElement || active instanceof HTMLTextAreaElement ? active : null;
    const pending = typing ? { dirty: typing.value !== typing.defaultValue, value: typing.value, start: typing.selectionStart, end: typing.selectionEnd } : null;
    this.inspectorKey = key;
    this.inspectorFor = about;
    // Removing the focused control makes Chrome fire its change event while
    // it is still in the page, which would commit what was half typed (a
    // field renamed to "m"). The typed text moves to the new control instead.
    rebuilding = true;
    try {
      side.replaceChildren(...(p ? this.partPanel(p, v) : this.cardPanel(v)), ...this.diagnosticsPanel());
      // Remember what each box showed, to tell typing from a fresh value later.
      for (const c of side.querySelectorAll<HTMLInputElement | HTMLTextAreaElement>("input, textarea")) c.defaultValue = c.value;
      if (!at) return;
      const target = this.find(side, at);
      target?.focus({ preventScroll: true });
      if (pending && (target instanceof HTMLInputElement || target instanceof HTMLTextAreaElement) && target.tagName === typing!.tagName) {
        if (pending.dirty) target.value = pending.value;
        try {
          target.setSelectionRange(pending.start, pending.end);
        } catch {
          // number inputs have no selection
        }
      }
    } finally {
      rebuilding = false;
    }
  }

  /** find returns the control a rebuilt panel has where locate found one,
   *  following a field this tab renamed. */
  private find(side: HTMLElement, at: Location): HTMLElement | undefined {
    let key = at.key;
    if (key.startsWith("field:") && !side.querySelector(`[data-key="${CSS.escape(key)}"]`)) {
      const renamed = this.renamedFields.get(key.slice("field:".length));
      if (renamed) key = `field:${key.slice("field:".length, key.lastIndexOf(".") + 1)}${renamed}`;
    }
    const scope = key ? side.querySelector<HTMLElement>(`[data-key="${CSS.escape(key)}"]`) : side;
    return scope ? controlsIn(side, scope)[at.index] : undefined;
  }

  /** draft keeps what was entered in a control that waits for a button
   *  (Add, Save binding) across rebuilds of the inspector. */
  private draft<T extends HTMLInputElement | HTMLSelectElement>(c: T, id: string): T {
    const saved = this.drafts.get(id);
    if (saved !== undefined) c.value = saved;
    const keep = () => this.drafts.set(id, c.value);
    c.addEventListener("input", keep);
    c.addEventListener("change", keep);
    return c;
  }

  private clearDrafts(prefix: string): void {
    for (const id of [...this.drafts.keys()]) if (id.startsWith(prefix)) this.drafts.delete(id);
  }

  private partPanel(p: PartView, v: View): HTMLElement[] {
    const row = (label: string, control: HTMLElement) => el("label", { class: "insp-row" }, el("span", {}, label), control);
    const text = (value: string, onChange: (s: string) => void) => {
      const i = el("input", { class: "input", type: "text" });
      i.value = value;
      onCommit(i, () => onChange(i.value));
      return i;
    };
    const number = (value: number, min: number, onChange: (n: number) => void) => {
      const i = el("input", { class: "input", type: "number", min: String(min) });
      i.value = String(value);
      onCommit(i, () => {
        const n = Math.round(Number(i.value));
        if (Number.isFinite(n) && n >= min) onChange(n);
      });
      return i;
    };
    const check = (value: boolean, onChange: (b: boolean) => void) => {
      const i = el("input", { type: "checkbox", class: "checkbox" });
      i.checked = value;
      onCommit(i, () => onChange(i.checked));
      return i;
    };
    const select = (value: string, options: string[], onChange: (s: string) => void) => {
      const s = el("select", { class: "input" }, ...options.map((o) => el("option", { value: o }, o || "—")));
      s.value = value;
      onCommit(s, () => onChange(s.value));
      return s;
    };

    const kind = select(p.kind, PART_KINDS, (k) => this.update(p, k === "field" ? { kind: k } : { kind: k, bind: "" }));
    const rows: HTMLElement[] = [
      row("Label", text(p.label, (s) => this.update(p, { label: s }))),
      row("Kind", kind),
    ];
    if (p.kind === "field") {
      const fields = ["", ...(v.fields ?? []).map((f) => f.name)];
      rows.push(row("Shows field", select(p.bind ?? "", fields, (b) => this.update(p, { bind: b }))));
    }
    // Settings in props; an empty choice removes the setting.
    const prop = (k: string) => (typeof p.props?.[k] === "string" ? (p.props[k] as string) : "");
    const setProp = (k: string, value: string) => {
      const props: Record<string, unknown> = { ...p.props };
      if (value) props[k] = value;
      else delete props[k];
      this.update(p, { props });
    };
    if (p.kind === "chart") {
      const cols = [...new Set(["", ...(p.columns ?? []), prop("x"), prop("y")])];
      rows.push(
        row("Chart type", select(prop("type") || "bar", ["bar", "line"], (t) => setProp("type", t))),
        row("Across (x)", select(prop("x"), cols, (c) => setProp("x", c))),
        row("Up (y)", select(prop("y"), cols, (c) => setProp("y", c))),
      );
    }
    if (p.kind === "image") rows.push(...this.imageSettings(p, v, prop, setProp));
    if (p.kind === "audio" || p.kind === "video") rows.push(...this.mediaSettings(p, v, prop, setProp));
    if (p.kind === "button") {
      rows.push(row("Tone", select(prop("tone") || "default", ["default", "primary", "danger"], (t) => setProp("tone", t === "default" ? "" : t))));
    }
    if (p.kind === "text") {
      // The defaults (body, left, default) are written as no setting.
      rows.push(row("Tone", select(prop("tone") || "default", ["default", "info", "success", "warning", "danger"], (t) => setProp("tone", t === "default" ? "" : t))));
      rows.push(
        row("Style", select(prop("style") || "body", ["body", "heading", "note"], (s) => setProp("style", s === "body" ? "" : s))),
        row("Align", select(prop("align") || "left", ["left", "center", "right"], (a) => setProp("align", a === "left" ? "" : a))),
      );
    }
    if (p.kind === "embed") {
      const url = text(prop("url"), (s) => setProp("url", s.trim()));
      url.type = "url";
      url.placeholder = "https://…";
      rows.push(row("Address", url));
    }
    rows.push(
      el(
        "div",
        { class: "insp-grid" },
        row("Row", number(p.row, 1, (n) => this.update(p, { row: n }))),
        row("Column", number(p.col, 1, (n) => this.update(p, { col: n }))),
        row("Width", number(p.span, 1, (n) => this.update(p, { span: n }))),
        row("Height", number(p.height, 1, (n) => this.update(p, { height: n }))),
      ),
      el(
        "div",
        { class: "insp-checks" },
        el("label", { class: "insp-check" }, check(p.visible, (b) => this.update(p, { visible: b })), "Visible"),
        el("label", { class: "insp-check" }, check(p.enabled, (b) => this.update(p, { enabled: b })), "Enabled"),
      ),
    );
    if (p.kind === "button") {
      rows.push(
        el(
          "div",
          { class: "insp-checks" },
          el(
            "label",
            { class: "insp-check" },
            check(!!p.agents, (b) => this.edit({ op: "setAction", ...this.owner(p), part: p.id, agents: b })),
            "Agents may press this (MCP)",
          ),
        ),
      );
    }

    const script = el("button", { type: "button", class: "btn" }, p.hasScript ? "Edit script" : "Add script");
    script.addEventListener("click", () => this.editScript({ ...this.owner(p), part: p.id }, `${p.label || p.id} script`));
    const del = el("button", { type: "button", class: "btn btn-danger" }, "Delete");
    del.addEventListener("click", () => this.deletePart(p));
    const back = el("button", { type: "button", class: "btn btn-link" }, "← Card");
    back.addEventListener("click", () => this.select(null));

    return [
      el("div", { class: "insp-head" }, back),
      el(
        "h2",
        { class: "insp-title" },
        el("span", { class: "badge" }, p.kind),
        ` ${p.id}`,
      ),
      el("p", { class: "insp-note" }, p.owner === "card" ? "On this card" : "On the background, shared by its cards"),
      ...rows,
      el("div", { class: "insp-actions" }, script, del),
    ];
  }

  private aiPanel(v: View): HTMLElement[] {
    if (!this.state.ai) return [];
    const box = el("section", { class: "ai-panel", "data-key": "ai" }, el("h3", { class: "insp-sub ai-title" }, "✦ Ask AI"));
    if (this.aiProposal) {
      const p = this.aiProposal;
      const apply = el("button", { type: "button", class: "btn btn-primary" }, "Apply");
      // Send the edits shown, so Apply works even after a reconnect.
      apply.addEventListener("click", () => this.send({ type: "aiApply", ops: p.ops ?? [] }));
      const discard = el("button", { type: "button", class: "btn" }, "Discard");
      discard.addEventListener("click", () => this.send({ type: "aiDiscard" }));
      const changes = p.changes ?? [];
      const problems = (p.diagnostics ?? []).length;
      box.append(
        el("p", { class: "ai-summary" }, p.summary || "Done."),
        changes.length > 0
          ? el("ol", { class: "ai-changes" }, ...changes.map((c) => el("li", {}, c)))
          : el("p", { class: "insp-note" }, "No changes."),
        ...(problems > 0 ? [el("p", { class: "ai-warn" }, `${problems} problem${problems === 1 ? "" : "s"} would remain after applying.`)] : []),
        el("div", { class: "insp-actions" }, ...(changes.length > 0 ? [apply] : []), discard),
        ...usageLine(p.usage),
      );
      return [box];
    }
    if (this.aiRunning) {
      const cancel = el("button", { type: "button", class: "btn" }, "Stop");
      cancel.addEventListener("click", () => this.send({ type: "aiCancel" }));
      box.append(
        el("p", { class: "ai-working" }, "Working on it…"),
        el(
          "ul",
          { class: "ai-steps" },
          ...this.aiSteps.map((s, i) => {
            const li = el("li", s.note ? { class: "ai-note" } : {}, s.text);
            if (s.note && i === this.aiSteps.length - 1) this.aiNoteEl = li;
            return li;
          }),
        ),
        el("div", { class: "insp-actions" }, cancel),
      );
      return [box];
    }
    const input = el("textarea", { class: "input ai-input", rows: "3", placeholder: "Describe what to build or change, e.g. “Add a button that exports the pending refunds”" });
    input.value = this.aiDraft;
    input.addEventListener("input", () => (this.aiDraft = input.value));
    const run = el("button", { type: "button", class: "btn btn-primary" }, "Ask");
    const go = () => {
      const request = input.value.trim();
      if (!request) return;
      this.aiRunning = true;
      this.aiSteps = [];
      this.aiDraft = "";
      this.send({ type: "aiAuthor", request, focus: v.kind === "card" ? { card: v.card } : { background: v.background } });
      this.refreshInspector();
    };
    run.addEventListener("click", go);
    input.addEventListener("keydown", (e) => {
      if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) go();
    });
    box.append(input, el("div", { class: "insp-actions" }, run, el("span", { class: "script-hint" }, "You review every change before it is saved")));
    return [box];
  }

  private cardPanel(v: View): HTMLElement[] {
    const out: HTMLElement[] = [el("h2", { class: "insp-title" }, v.title), ...this.aiPanel(v)];
    if (v.kind === "card") {
      const name = el("input", { class: "input", type: "text" });
      name.value = v.title;
      onCommit(name, () => this.edit({ op: "renameCard", card: v.card, name: name.value }));
      out.push(el("label", { class: "insp-row" }, el("span", {}, "Card name"), name));
    } else {
      out.push(el("p", { class: "insp-note" }, "Every record of this background is a card. Its parts are shared by all of them."));
    }

    const palette = el(
      "div",
      { class: "palette" },
      ...PART_KINDS.map((k) => {
        const b = el("button", { type: "button", class: "btn" }, k);
        b.addEventListener("click", () =>
          this.edit({ op: "addPart", ...(v.kind === "card" ? { card: v.card } : { background: v.background }), set: { kind: k, label: capitalize(k) } }),
        );
        return b;
      }),
    );
    out.push(el("h3", { class: "insp-sub" }, "Add a part"), palette);
    out.push(...this.backgroundPanel(v), ...this.sourcesPanel(v), ...this.lookPanel(v), ...this.emailsPanel(v), ...this.picturesPanel(v), ...this.agentsPanel(v), ...this.exportPanel());

    const scripts: HTMLElement[] = [];
    const scriptButton = (label: string, op: EditOp, title: string) => {
      const b = el("button", { type: "button", class: "btn" }, label);
      b.addEventListener("click", () => this.editScript(op, title));
      scripts.push(b);
    };
    if (v.kind === "card") scriptButton("Card script", { card: v.card }, `${v.title} script`);
    if (v.background) scriptButton("Background script", { background: v.background }, "Background script");
    scriptButton("Stack script", {}, `${v.stack} stack script`);
    out.push(el("h3", { class: "insp-sub" }, "Scripts"), el("div", { class: "palette" }, ...scripts));

    const newCard = el("button", { type: "button", class: "btn" }, "New card");
    newCard.addEventListener("click", async () => {
      const r = await dialog("ask", "Name of the new card");
      if (r.ok && r.value?.trim()) this.edit({ op: "addCard", name: r.value.trim() });
    });
    const actions = el("div", { class: "insp-actions" }, newCard);
    if (v.kind === "card") {
      const del = el("button", { type: "button", class: "btn btn-danger" }, "Delete card");
      del.addEventListener("click", async () => {
        if (await confirmDanger(`Delete the card "${v.title}"?`, "The card, its parts and its scripts go from the stack. You can undo this.", "Delete card"))
          this.edit({ op: "deleteCard", card: v.card });
      });
      actions.append(del);
    }
    out.push(actions);
    return out;
  }

  /** backgroundPanel edits the current background: its name, binding and fields. */
  private backgroundPanel(v: View): HTMLElement[] {
    const info = v.backgroundInfo;
    if (!v.background || !info) return [];
    const background = v.background;
    const fields = v.fields ?? [];
    const sources = v.sources ?? [];
    const text = (value: string, onChange: (s: string) => void, attrs: Record<string, string> = {}) => {
      const i = el("input", { class: "input", type: "text", ...attrs });
      i.value = value;
      onCommit(i, () => onChange(i.value.trim()));
      return i;
    };
    const select = (value: string, options: [string, string][]) => {
      const s = el("select", { class: "input" }, ...options.map(([v, label]) => el("option", { value: v }, label)));
      s.value = value;
      return s;
    };
    const row = (label: string, control: HTMLElement) => el("label", { class: "insp-row" }, el("span", {}, label), control);
    const out: HTMLElement[] = [el("h3", { class: "insp-sub" }, "Background")];
    out.push(row("Name", text(info.name, (name) => this.edit({ op: "updateBackground", background, backgroundSet: { name } }))));

    // The binding changes as a whole: source, table or path, and key are checked together.
    const drafts = `binding:${background}:`;
    const source = this.draft(select(info.source ?? "", [["", "None (a template for cards)"], ...sources.map((s): [string, string] => [s.name, `${s.name} (${s.kind})`])]), drafts + "source");
    const where = this.draft(text(info.table || info.path || "", () => {}, { placeholder: "table, or /path for rest" }), drafts + "where");
    const key = this.draft(select(info.key ?? "", [["", "—"], ...fields.map((f): [string, string] => [f.name, f.name])]), drafts + "key");
    const kindOf = () => sources.find((s) => s.name === source.value)?.kind;
    const whereRow = row(kindOf() === "rest" ? "Path" : "Table", where);
    const keyRow = row("Key field", key);
    const sync = () => {
      whereRow.hidden = keyRow.hidden = source.value === "";
      whereRow.querySelector("span")!.textContent = kindOf() === "rest" ? "Path" : "Table";
    };
    source.addEventListener("change", sync);
    sync();
    const bind = el("button", { type: "button", class: "btn" }, "Save binding");
    bind.addEventListener("click", () => {
      this.clearDrafts(drafts);
      const rest = kindOf() === "rest";
      const bound = source.value !== "";
      this.edit({
        op: "updateBackground",
        background,
        backgroundSet: {
          source: source.value,
          table: bound && !rest ? where.value.trim() : "",
          path: bound && rest ? where.value.trim() : "",
          key: bound ? key.value : "",
        },
      });
    });
    out.push(row("Data source", source), whereRow, keyRow, el("div", { class: "insp-actions insp-actions-tight" }, bind));

    // Fields, each opening to its settings.
    out.push(el("h3", { class: "insp-sub" }, `Fields (${fields.length})`));
    if (info.source && sources.find((s) => s.name === info.source)?.kind === "postgres") {
      out.push(el("p", { class: "insp-note" }, "Changing fields changes the stack, not the database; elmsley check --live compares them."));
    }
    for (const f of fields) {
      // Built before a rename by this tab? Use the field's new name.
      const current = () => this.renamedFields.get(`${background}.${f.name}`) ?? f.name;
      const update = (fieldSet: EditOp["fieldSet"]) => this.edit({ op: "updateField", background, field: current(), fieldSet });
      const type = select(f.type, FIELD_TYPES.map((t): [string, string] => [t, t]));
      onCommit(type, () => update({ type: type.value as FieldInfo["type"] }));
      const body: HTMLElement[] = [
        row(
          "Name",
          text(f.name, (name) => {
            if (!name || name === f.name) return;
            if (this.openField === `${background}.${f.name}`) this.openField = `${background}.${name}`;
            update({ name });
            this.renamedFields.set(`${background}.${f.name}`, name);
          }),
        ),
        row("Label", text(f.label ?? "", (label) => update({ label }), { placeholder: f.name })),
        row("Type", type),
      ];
      if (f.type === "text") {
        body.push(
          row(
            "Choices",
            text((f.enum ?? []).join(", "), (s) => update({ enum: s.split(",").map((c) => c.trim()).filter(Boolean) }), { placeholder: "any text; or a, b, c" }),
          ),
        );
      }
      const checks = el("div", { class: "insp-checks" });
      const check = (label: string, on: boolean, set: (b: boolean) => void) => {
        const c = el("input", { type: "checkbox", class: "checkbox" });
        c.checked = on;
        onCommit(c, () => set(c.checked));
        checks.append(el("label", { class: "insp-check" }, c, label));
      };
      check("Required", !!f.required, (required) => update({ required }));
      if (f.type === "text") check("Multiline", !!f.multiline, (multiline) => update({ multiline }));
      body.push(checks);
      if (f.name !== info.key) {
        const del = el("button", { type: "button", class: "btn btn-danger" }, "Delete field");
        del.addEventListener("click", async () => {
          if (await confirmDanger(`Delete the field "${current()}"?`, "Its sample values go too. You can undo this.", "Delete field"))
            this.edit({ op: "deleteField", background, field: current() });
        });
        body.push(el("div", { class: "insp-actions insp-actions-tight" }, del));
      }
      const open = this.openField === `${background}.${f.name}`;
      const item = el(
        "details",
        { class: "field-item", "data-key": `field:${background}.${f.name}`, ...(open ? { open: "" } : {}) },
        el("summary", {}, el("span", { class: "field-name" }, f.name), el("span", { class: "field-type" }, f.name === info.key ? `${f.type} · key` : f.type)),
        ...body,
      );
      item.addEventListener("toggle", () => {
        // Toggle events are queued, so one may arrive from a section that a
        // rebuild has replaced, carrying the field's old name.
        if (!item.isConnected) return;
        if (item.open) this.openField = `${background}.${f.name}`;
        else if (this.openField === `${background}.${f.name}`) this.openField = "";
      });
      out.push(item);
    }
    const addField = el("button", { type: "button", class: "btn", "data-key": "add-field" }, "Add field");
    addField.addEventListener("click", async () => {
      const r = await dialog("ask", "Name of the new field (letters, digits and _)");
      const name = r.value?.trim();
      if (r.ok && name) {
        this.openField = `${background}.${name}`;
        this.edit({ op: "addField", background, fieldSet: { name, type: "text" } });
      }
    });
    out.push(el("div", { class: "insp-actions insp-actions-tight" }, addField));
    return out;
  }

  /** sourcesPanel lists the stack's data sources and adds or removes them. */
  private sourcesPanel(v: View): HTMLElement[] {
    const out: HTMLElement[] = [el("h3", { class: "insp-sub" }, "Data sources")];
    const sources = v.sources ?? [];
    if (sources.length === 0) out.push(el("p", { class: "insp-note" }, "None yet. A sqlite source keeps records in a file beside the stack and needs no setup; postgres and rest connection details go in elmsley.yaml."));
    const list = el("ul", { class: "source-list" });
    for (const s of sources) {
      const del = el("button", { type: "button", class: "btn btn-link", "aria-label": `Remove source ${s.name}`, "data-key": `source:${s.name}` }, "Remove");
      del.addEventListener("click", async () => {
        if (await confirmDanger(`Remove the source "${s.name}"?`, "Backgrounds bound to it must be unbound first. You can undo this.", "Remove source"))
          this.edit({ op: "setSource", name: s.name });
      });
      list.append(el("li", {}, el("span", { class: "field-name" }, s.name), el("span", { class: "field-type" }, s.kind), del));
    }
    if (sources.length > 0) out.push(list);
    const name = this.draft(el("input", { class: "input", type: "text", placeholder: "billing-db", "aria-label": "New source name" }), "source-add:name");
    const kind = this.draft(
      el(
        "select",
        { class: "input", "aria-label": "New source kind" },
        el("option", { value: "sqlite" }, "sqlite"),
        el("option", { value: "postgres" }, "postgres"),
        el("option", { value: "rest" }, "rest"),
      ),
      "source-add:kind",
    );
    const add = el("button", { type: "button", class: "btn" }, "Add");
    add.addEventListener("click", () => {
      if (!name.value.trim()) return;
      this.edit({ op: "setSource", name: name.value.trim(), kind: kind.value });
      this.clearDrafts("source-add:");
    });
    out.push(el("div", { class: "source-add", "data-key": "source-add" }, name, kind, add));
    return out;
  }

  /** imageSettings choose an image part's picture (one of the stack's, an
   *  upload, or a web address), its alt text and how it fits. */
  private imageSettings(p: PartView, v: View, prop: (k: string) => string, setProp: (k: string, value: string) => void): HTMLElement[] {
    const src = prop("src");
    const assets = (v.assets ?? []).filter((a) => assetKind(a) === "image");
    const grid = el("div", { class: "asset-grid", role: "group", "aria-label": "The stack's pictures", "data-key": "assets" });
    for (const a of assets) {
      const name = a.slice("assets/".length);
      const b = el(
        "button",
        { type: "button", class: "asset", "aria-pressed": String(a === src), title: name, "aria-label": `Use ${name}` },
        el("img", { src: "/" + a.split("/").map(encodeURIComponent).join("/"), alt: "" }),
        el("span", {}, name),
      );
      b.addEventListener("click", () => setProp("src", a));
      grid.append(b);
    }
    const file = el("input", { type: "file", accept: ".png,.jpg,.jpeg,.gif,.webp,.svg", class: "sr-only", "aria-label": "Upload a picture" });
    file.addEventListener("change", () => {
      const f = file.files?.[0];
      if (f) this.upload(f, p);
      file.value = "";
    });
    const uploadBtn = el("button", { type: "button", class: "btn" }, "Upload a picture…");
    uploadBtn.addEventListener("click", () => file.click());

    const web = el("input", { class: "input", type: "url", placeholder: "https://…", "aria-label": "Picture from the web" });
    web.value = src.startsWith("https://") ? src : "";
    onCommit(web, () => {
      const url = web.value.trim();
      if (url === "" || url.startsWith("https://")) setProp("src", url);
      else toast("A picture from the web needs an https:// address", "error");
    });
    const alt = el("input", { class: "input", type: "text", placeholder: "What the picture shows" });
    alt.value = prop("alt");
    onCommit(alt, () => setProp("alt", alt.value.trim()));
    const fit = el("select", { class: "input" }, el("option", { value: "contain" }, "Whole picture (contain)"), el("option", { value: "cover" }, "Fill the part (cover)"));
    fit.value = prop("fit") || "contain";
    onCommit(fit, () => setProp("fit", fit.value === "contain" ? "" : fit.value));

    const row = (label: string, control: HTMLElement) => el("label", { class: "insp-row" }, el("span", {}, label), control);
    const out: HTMLElement[] = [el("h3", { class: "insp-sub" }, "Picture")];
    out.push(assets.length ? grid : el("p", { class: "insp-note" }, "This stack has no pictures yet."));
    out.push(el("div", { class: "insp-actions insp-actions-tight" }, uploadBtn, file), row("Or from the web", web), row("Alt text", alt));
    if (src && !prop("alt")) out.push(el("p", { class: "insp-note insp-warn" }, "Add alt text, so people who can't see the picture know what it shows."));
    out.push(row("Fit", fit));
    return out;
  }

  /** lookPanel sets the stack's accent colour and default theme. */
  private lookPanel(v: View): HTMLElement[] {
    const accent = v.theme?.accent ?? "";
    const colour = el("input", { type: "color", class: "colour-pick", "aria-label": "Accent colour" });
    colour.value = accent || "#5e6ad2";
    onCommit(colour, () => this.edit({ op: "setTheme", themeSet: { accent: colour.value } }));
    const reset = el("button", { type: "button", class: "btn btn-link" }, "Use Elmsley's");
    reset.disabled = accent === "";
    reset.addEventListener("click", () => this.edit({ op: "setTheme", themeSet: { accent: "" } }));
    const mode = el(
      "select",
      { class: "input" },
      el("option", { value: "system" }, "The system's"),
      el("option", { value: "light" }, "Light"),
      el("option", { value: "dark" }, "Dark"),
    );
    mode.value = v.theme?.mode ?? "system";
    onCommit(mode, () => this.edit({ op: "setTheme", themeSet: { mode: mode.value as "system" | "light" | "dark" } }));
    return [
      el("h3", { class: "insp-sub" }, "Look"),
      el("div", { class: "insp-row" }, el("span", {}, "Accent colour"), el("div", { class: "colour-row" }, colour, el("code", {}, accent || "Elmsley's"), reset)),
      el("label", { class: "insp-row" }, el("span", {}, "Theme until people choose"), mode),
      el("p", { class: "insp-note" }, "Buttons and accent text stay readable: Elmsley adjusts the shade where the colour is too pale or too dark."),
    ];
  }

  /** mediaSettings choose an audio or video part's file (one of the stack's,
   *  an upload, or a web address), and a video's poster and captions. */
  private mediaSettings(p: PartView, v: View, prop: (k: string) => string, setProp: (k: string, value: string) => void): HTMLElement[] {
    const row = (label: string, control: HTMLElement) => el("label", { class: "insp-row" }, el("span", {}, label), control);
    const assets = v.assets ?? [];
    // A select of the stack's files of one kind, with none; then an upload.
    const pick = (key: string, kind: string, label: string, none: string) => {
      const files = assets.filter((a) => assetKind(a) === kind);
      const current = prop(key);
      // A file from the web is set in its own box; here it shows as none.
      const web = current.startsWith("https://");
      const s = el("select", { class: "input" }, el("option", { value: "" }, web ? "From the web (below)" : none), ...files.map((a) => el("option", { value: a }, a.slice("assets/".length))));
      if (current && !web && !files.includes(current)) s.append(el("option", { value: current }, current));
      s.value = web ? "" : current;
      onCommit(s, () => setProp(key, s.value));
      const file = el("input", { type: "file", accept: ASSET_KINDS[kind].exts.join(","), class: "sr-only", "aria-label": `Upload ${label.toLowerCase()}` });
      file.addEventListener("change", () => {
        const f = file.files?.[0];
        if (f) this.upload(f, p, key);
        file.value = "";
      });
      const up = el("button", { type: "button", class: "btn" }, "Upload…");
      up.addEventListener("click", () => file.click());
      return [row(label, s), el("div", { class: "insp-actions insp-actions-tight" }, up, file)];
    };
    const kind = p.kind;
    const out: HTMLElement[] = [el("h3", { class: "insp-sub" }, kind === "video" ? "Video" : "Audio"), ...pick("src", kind, "File", "None")];
    const web = el("input", { class: "input", type: "url", placeholder: "https://…", "aria-label": `${kind} from the web` });
    web.value = prop("src").startsWith("https://") ? prop("src") : "";
    onCommit(web, () => {
      const url = web.value.trim();
      if (url === "" || url.startsWith("https://")) setProp("src", url);
      else toast("A file from the web needs an https:// address", "error");
    });
    out.push(row("Or from the web", web));
    if (kind === "video") {
      out.push(...pick("poster", "image", "Poster", "None"), ...pick("captions", "captions", "Captions", "None"));
      if (prop("src") && !prop("captions")) out.push(el("p", { class: "insp-note insp-warn" }, "Add captions (a WebVTT .vtt file), so people who can't hear the video can follow it."));
    }
    out.push(el("p", { class: "insp-note" }, "The label names it for screen readers. It never plays by itself."));
    return out;
  }

  /** picturesPanel lists the stack's files (pictures, audio, video and
   *  captions), to delete ones no longer
   *  wanted (one an image part shows is refused). Uploading is done from an
   *  image part. */
  private picturesPanel(v: View): HTMLElement[] {
    const assets = v.assets ?? [];
    const out: HTMLElement[] = [el("h3", { class: "insp-sub" }, "Files")];
    if (assets.length === 0) {
      out.push(el("p", { class: "insp-note" }, "None yet. Add an image, audio or video part, then upload a file from its settings."));
      return out;
    }
    const list = el("ul", { class: "source-list" });
    for (const a of assets) {
      const name = a.slice("assets/".length);
      const kind = assetKind(a);
      const del = el("button", { type: "button", class: "btn btn-link", "aria-label": `Delete ${name}`, "data-key": `asset:${a}` }, "Delete");
      del.addEventListener("click", async () => {
        if (await confirmDanger(`Delete ${name}?`, "It goes from the stack's assets. You can undo this.", "Delete file")) this.edit({ op: "deleteAsset", name: a });
      });
      // Pictures get a thumbnail; other files say what they are.
      const thumb =
        kind === "image"
          ? el("img", { class: "asset-thumb", src: "/" + a.split("/").map(encodeURIComponent).join("/"), alt: "" })
          : el("span", { class: "asset-thumb asset-kind", "aria-hidden": "true" }, { audio: "♪", video: "▶", captions: "CC" }[kind] ?? "?");
      list.append(el("li", {}, thumb, el("span", { class: "field-name" }, name), del));
    }
    out.push(list);
    return out;
  }

  /** emailsPanel lists the stack's email templates, which scripts send with
   *  email.send(to: …, template: "name", data: record). */
  private emailsPanel(v: View): HTMLElement[] {
    const emails = v.emails ?? [];
    const out: HTMLElement[] = [el("h3", { class: "insp-sub" }, "Email templates")];
    if (emails.length === 0) {
      out.push(el("p", { class: "insp-note" }, "None yet. Scripts send one with email.send(to: …, template: \"name\", data: record)."));
    } else {
      const list = el("ul", { class: "source-list" });
      for (const e of emails) {
        const open = el("button", { type: "button", class: "btn btn-link", "aria-label": `Edit email template ${e.name}`, "data-key": `email:${e.name}` }, "Edit");
        open.addEventListener("click", () => this.editEmail(v, e));
        list.append(el("li", {}, el("span", { class: "field-name" }, e.name), el("span", { class: "field-type" }, e.subject), open));
      }
      out.push(list);
    }
    const add = el("button", { type: "button", class: "btn" }, "New template");
    add.addEventListener("click", async () => {
      const r = await dialog("ask", "Name of the new template (e.g. overdue-reminder)");
      const name = r.ok ? r.value?.trim() : "";
      if (name) this.editEmail(v, { name, subject: "", body: "", background: v.backgroundInfo?.source ? v.background : undefined }, true);
    });
    out.push(el("div", { class: "insp-actions insp-actions-tight" }, add));
    return out;
  }

  /** editEmail opens a template in a dialog; saving sends setEmail. */
  private editEmail(v: View, e: EmailTemplate, isNew = false): void {
    const records = (v.nav ?? []).filter((n) => n.kind === "records");
    const background = el(
      "select",
      { class: "input", "aria-label": "Filled from" },
      el("option", { value: "" }, "Any record (not checked)"),
      ...records.map((n) => el("option", { value: n.id }, n.name)),
    );
    background.value = e.background ?? "";
    const subject = el("input", { class: "dialog-input", type: "text", "aria-label": "Subject" });
    subject.value = e.subject;
    const body = el("textarea", { class: "dialog-input email-body", rows: "10", "aria-label": "Body" });
    body.value = e.body;
    const cancel = el("button", { type: "button", class: "btn" }, "Cancel");
    const save = el("button", { type: "submit", class: "btn btn-primary" }, "Save");
    const actions = el("div", { class: "dialog-actions" });
    if (!isNew) {
      const del = el("button", { type: "button", class: "btn btn-danger" }, "Delete");
      del.addEventListener("click", async () => {
        if (!(await confirmDanger(`Delete the email template "${e.name}"?`, "Scripts that send it will fail until they use another. You can undo this.", "Delete template"))) return;
        this.edit({ op: "deleteEmail", name: e.name });
        d.close();
      });
      actions.append(del);
    }
    actions.append(cancel, save);
    const row = (label: string, control: HTMLElement) => el("label", { class: "insp-row" }, el("span", {}, label), control);
    const form = el(
      "form",
      { method: "dialog" },
      el("p", { class: "dialog-prompt" }, `Email template ${e.name}`),
      el("p", { class: "insp-note" }, "Write {{field}} for a field of the record a script sends as data:, or {{customer.email}} inside it."),
      row("Filled from", background),
      row("Subject", subject),
      row("Body", body),
      actions,
    );
    const d = el("dialog", { class: "dialog dialog-wide" }, form);
    d.addEventListener("close", () => d.remove());
    cancel.addEventListener("click", () => d.close());
    form.addEventListener("submit", (ev) => {
      ev.preventDefault();
      this.edit({ op: "setEmail", name: e.name, emailSet: { subject: subject.value, body: body.value, background: background.value } });
      d.close();
    });
    document.body.append(d);
    d.showModal();
    subject.focus();
  }

  /** exportPanel makes a desktop app of the stack: a player for the chosen
   *  platform with the stack inside, starting from its seed data. */
  private exportPanel(): HTMLElement[] {
    const platforms = this.state.export ?? [];
    if (!platforms.length) return [];
    if (!platforms.some((p) => p.id === this.exportPlatform)) this.exportPlatform = thisPlatform(platforms.map((p) => p.id));
    const pick = el("select", { class: "input" }, ...platforms.map((p) => el("option", { value: p.id }, p.name)));
    pick.value = this.exportPlatform;
    const go = el("button", { type: "button", class: "btn" }, this.exporting ? "Preparing…" : "Export as app");
    go.disabled = this.exporting;
    const note = el("p", { class: "insp-note" }, exportNote(this.exportPlatform));
    pick.addEventListener("change", () => {
      this.exportPlatform = pick.value;
      note.textContent = exportNote(pick.value);
    });
    go.addEventListener("click", () => {
      this.exporting = true;
      go.disabled = true;
      go.textContent = "Preparing…";
      this.send({ type: "exportApp", platform: this.exportPlatform });
    });
    return [
      el("h3", { class: "insp-sub" }, "Desktop app"),
      el("label", { class: "insp-row" }, el("span", {}, "Platform"), pick),
      el("div", { class: "insp-row" }, go),
      note,
    ];
  }

  /** onDownload saves an exported app, through the browser's downloads. */
  onDownload(url: string, name: string): void {
    this.exporting = false;
    const a = el("a", { href: url, download: name, hidden: "" });
    document.body.append(a);
    a.click();
    a.remove();
    toast(`Downloading ${name}`);
    this.refreshInspector();
  }

  /** agentsPanel shows and sets what the stack offers AI agents over MCP:
   *  record access here, and buttons from each button's own panel. */
  private agentsPanel(v: View): HTMLElement[] {
    const records = v.mcp?.records ?? "none";
    const actions = v.mcp?.actions ?? [];
    const choices: [string, string][] = [
      ["none", "No records"],
      ["read", "Read records"],
      ["write", "Read and change records"],
    ];
    const access = el("select", { class: "input" }, ...choices.map(([value, label]) => el("option", { value }, label)));
    access.value = records;
    onCommit(access, async () => {
      const chosen = access.value;
      if (chosen === "write") {
        const r = await dialog("confirm", "They can create, change and delete records, acting as the user they connect as. The stack's own checks (beforeSave) still apply.", {
          title: "Let AI agents change records?",
          ok: "Let them",
        });
        if (!r.ok) {
          access.value = records;
          return;
        }
      }
      this.edit({ op: "setMCP", mcpSet: { records: chosen as "none" | "read" | "write" } });
    });
    const out: HTMLElement[] = [
      el("h3", { class: "insp-sub" }, "AI agents (MCP)"),
      el("label", { class: "insp-row" }, el("span", {}, "Records"), access),
    ];
    if (records === "none" && actions.length === 0) {
      out.push(el("p", { class: "insp-note" }, "Agents get nothing from this stack. Select a button to let agents press it."));
      return out;
    }
    const offered: string[] = [];
    if (records === "read") offered.push("read records");
    if (records === "write") offered.push("read, create, change and delete records");
    if (actions.length > 0) offered.push(`press ${actions.length === 1 ? "one button" : `${actions.length} buttons`}`);
    out.push(el("p", { class: "insp-note insp-warn" }, `Agents can ${offered.join(" and ")}, acting as the user they connect as.`));
    if (actions.length > 0) {
      const list = el("ul", { class: "source-list" });
      for (const name of actions) {
        const del = el("button", { type: "button", class: "btn btn-link", "aria-label": `Stop agents pressing ${name}`, "data-key": `action:${name}` }, "Remove");
        del.addEventListener("click", () => this.edit({ op: "setMCP", mcpSet: { actions: actions.filter((a) => a !== name) } }));
        list.append(el("li", {}, el("span", { class: "field-name" }, name), el("span", { class: "field-type" }, "button"), del));
      }
      out.push(list);
    }
    return out;
  }

  private diagnosticsPanel(): HTMLElement[] {
    if (this.diagnostics.length === 0) return [el("p", { class: "insp-ok" }, "No problems found")];
    return [
      el("h3", { class: "insp-sub" }, `Problems (${this.diagnostics.length})`),
      el("ul", { class: "diagnostics" }, ...this.diagnostics.map((d) => this.diagnosticItem(d))),
    ];
  }

  private diagnosticItem(d: Diagnostic): HTMLElement {
    const li = el("li", { class: `diag diag-${d.severity}` }, el("span", { class: "diag-where" }, `${d.file}:${d.line}`), el("span", {}, d.message));
    const op = opForPath(d.file);
    if (op) {
      li.classList.add("clickable");
      li.addEventListener("click", () => this.editScript(op, d.file, d.line));
    }
    return li;
  }

  // -------------------------------------------------------------------------
  // Scripts

  private async editScript(target: EditOp, title: string, line?: number): Promise<void> {
    const script = await new Promise<{ path: string; text: string }>((resolve) => {
      this.pendingScript = resolve;
      this.send({ type: "script", op: target });
    });
    this.openScript?.close();
    this.openScript = new ScriptEditor(
      title,
      script.path,
      script.text,
      (text) => this.edit({ op: "setScript", ...target, script: text }),
      () => {
        this.openScript = null;
      },
      this.state.ai ? (mode, text, instruction) => this.send({ type: "aiScript", mode, op: target, text, instruction }) : null,
    );
    this.openScript.showDiagnostics(this.diagnostics);
    if (line) this.openScript.goToLine(line);
  }
}

/** ScriptEditor is a dialog for editing one script. */
type AskScript = (mode: "explain" | "fix", text: string, instruction: string) => void;

class ScriptEditor {
  private readonly d: HTMLDialogElement;
  private readonly text: HTMLTextAreaElement;
  private readonly hl = el("pre", { class: "code-hl", "aria-hidden": "true" });
  private readonly gutter = el("div", { class: "code-gutter", "aria-hidden": "true" });
  private marks: Mark[] = [];
  private readonly list = el("ul", { class: "diagnostics" });
  private readonly aiOut = el("div", { class: "ai-out", hidden: "" });
  private beforeAI: string | null = null; // text before an AI fix, for undo

  constructor(
    title: string,
    private readonly path: string,
    source: string,
    save: (text: string) => void,
    onClose: () => void,
    ask: AskScript | null,
  ) {
    // The textarea's text is transparent over a highlighted copy, kept in
    // step on every input and scroll.
    this.text = el("textarea", { class: "code", spellcheck: "false", wrap: "off", "aria-label": title });
    this.text.value = source;
    this.text.addEventListener("input", () => this.paint());
    this.text.addEventListener("scroll", () => {
      this.hl.scrollTop = this.text.scrollTop;
      this.hl.scrollLeft = this.text.scrollLeft;
      this.gutter.scrollTop = this.text.scrollTop;
    });
    this.text.addEventListener("keydown", (e) => {
      if (e.key === "Tab" && !e.shiftKey) {
        e.preventDefault();
        this.text.setRangeText("  ", this.text.selectionStart, this.text.selectionEnd, "end");
      } else if ((e.metaKey || e.ctrlKey) && e.key === "s") {
        e.preventDefault();
        save(this.text.value);
      }
    });
    const saveBtn = el("button", { type: "button", class: "btn btn-primary" }, "Save");
    saveBtn.addEventListener("click", () => save(this.text.value));
    const closeBtn = el("button", { type: "button", class: "btn" }, "Close");
    closeBtn.addEventListener("click", () => this.close());
    const aiBar: HTMLElement[] = [];
    if (ask) {
      const instruction = el("input", { type: "text", class: "input ai-instruction", placeholder: "Describe a change for the AI (optional)" });
      const explain = el("button", { type: "button", class: "btn" }, "Explain");
      explain.addEventListener("click", () => {
        this.showAIBusy("Reading the script…");
        ask("explain", this.text.value, "");
      });
      const fix = el("button", { type: "button", class: "btn" }, "✦ Fix with AI");
      fix.addEventListener("click", () => {
        this.showAIBusy("Writing a new version…");
        ask("fix", this.text.value, instruction.value);
      });
      instruction.addEventListener("keydown", (e) => {
        if (e.key === "Enter") {
          e.preventDefault();
          fix.click();
        }
      });
      aiBar.push(el("div", { class: "ai-bar" }, instruction, explain, fix));
    }
    this.d = el(
      "dialog",
      { class: "dialog script-dialog" },
      el("div", { class: "script-head" }, el("strong", {}, title), el("span", { class: "script-path" }, path)),
      ...aiBar,
      el("div", { class: "code-wrap" }, this.gutter, el("div", { class: "code-area" }, this.hl, this.text)),
      this.aiOut,
      this.list,
      el("div", { class: "dialog-actions" }, el("span", { class: "script-hint" }, "⌘S to save · Tab indents"), closeBtn, saveBtn),
    );
    this.d.addEventListener("close", () => {
      this.d.remove();
      onClose();
    });
    document.body.append(this.d);
    this.paint();
    this.d.showModal();
    this.text.focus();
  }

  /** setText replaces the script text, as an AI fix or its undo does. */
  private setText(text: string): void {
    this.text.value = text;
    this.paint();
  }

  /** paint redraws the highlighted copy and the gutter's line numbers and markers. */
  private paint(): void {
    this.hl.replaceChildren(...renderCode(this.text.value, this.marks));
    const lines = this.text.value.split("\n").length;
    const rows: HTMLElement[] = [];
    for (let n = 1; n <= lines; n++) {
      const here = this.marks.filter((m) => m.line === n);
      const sev = here.some((m) => m.severity === "error") ? "error" : here.length ? "warning" : "";
      const row = el("div", sev ? { class: `line-${sev}`, title: here.map((m) => m.message).join("\n") } : {}, String(n));
      rows.push(row);
    }
    this.gutter.replaceChildren(...rows);
    this.hl.scrollTop = this.text.scrollTop;
    this.gutter.scrollTop = this.text.scrollTop;
  }

  close(): void {
    if (this.d.open) this.d.close();
  }

  private showAIBusy(message: string): void {
    this.aiOut.hidden = false;
    this.aiOut.replaceChildren(el("p", { class: "ai-working" }, message));
  }

  /** showAIResult shows an explanation, or puts a fix in the editor (unsaved). Null clears it. */
  showAIResult(r: AIResult | null): void {
    if (!r) {
      this.aiOut.hidden = true;
      return;
    }
    this.aiOut.hidden = false;
    if (r.explanation !== undefined) {
      this.aiOut.replaceChildren(el("p", { class: "ai-summary" }, r.explanation), ...usageLine(r.usage));
      return;
    }
    if (r.fix) {
      this.beforeAI = this.text.value;
      this.setText(r.fix.script);
      const undo = el("button", { type: "button", class: "btn btn-link" }, "Undo AI change");
      undo.addEventListener("click", () => {
        if (this.beforeAI !== null) this.setText(this.beforeAI);
        this.beforeAI = null;
        this.aiOut.hidden = true;
      });
      this.aiOut.replaceChildren(el("p", { class: "ai-summary" }, `${r.fix.summary} Not saved yet: review it, then Save.`), undo, ...usageLine(r.fix.usage));
    }
  }

  showDiagnostics(all: Diagnostic[]): void {
    const mine = all.filter((d) => d.file === this.path);
    this.marks = mine;
    this.paint();
    this.list.replaceChildren(
      ...mine.map((d) => {
        const li = el("li", { class: `diag diag-${d.severity} clickable` }, el("span", { class: "diag-where" }, `line ${d.line}`), el("span", {}, d.message));
        li.addEventListener("click", () => this.goToLine(d.line, d.col));
        return li;
      }),
    );
    this.list.hidden = mine.length === 0;
  }

  goToLine(line: number, col = 1): void {
    const lines = this.text.value.split("\n");
    let offset = 0;
    for (let i = 0; i < line - 1 && i < lines.length; i++) offset += lines[i].length + 1;
    offset += col - 1;
    this.text.focus();
    this.text.setSelectionRange(offset, offset);
    const lineHeight = parseFloat(getComputedStyle(this.text).lineHeight) || 20;
    this.text.scrollTop = Math.max(0, (line - 3) * lineHeight);
  }
}

/** opForPath maps a script's file path back to the edit target that owns it. */
export function opForPath(path: string): EditOp | null {
  if (path === "stack.pat") return {};
  const m = /^(cards|backgrounds)\/([^/]+)\/(?:(card|background)\.pat|parts\/([^/]+)\.pat)$/.exec(path);
  if (!m) return null;
  const owner: EditOp = m[1] === "cards" ? { card: m[2] } : { background: m[2] };
  return m[4] ? { ...owner, part: m[4] } : owner;
}

/**
 * onCommit runs fn when a control's value is committed. A control the
 * inspector has just replaced is ignored: removing a focused, edited input
 * fires change with whatever was half typed, which the new control has
 * taken over.
 */
const CONTROLS = "input, select, textarea, button, summary";

/** Location names a control in the inspector so it can be found again
 *  after a rebuild: by the data-key of the part of the panel it is in (a
 *  field, the AI panel, the add-source form) and its position there, so
 *  parts that grow or shrink do not move it. Controls outside any keyed
 *  part are numbered among themselves. */
interface Location {
  key: string;
  index: number;
}

function controlsIn(side: HTMLElement, scope: HTMLElement): HTMLElement[] {
  const all = [...scope.querySelectorAll<HTMLElement>(CONTROLS)];
  if (scope.matches(CONTROLS)) all.unshift(scope);
  return scope === side ? all.filter((c) => !c.closest("[data-key]")) : all;
}

function locate(side: HTMLElement, control: HTMLElement): Location | null {
  const keyed = control.closest<HTMLElement>("[data-key]");
  const scope = keyed && side.contains(keyed) ? keyed : side;
  const index = controlsIn(side, scope).indexOf(control);
  return index < 0 ? null : { key: scope === side ? "" : scope.dataset.key!, index };
}

// rebuilding is true while the inspector replaces its controls.
let rebuilding = false;

function onCommit(control: HTMLElement, fn: () => void): void {
  const commit = () => {
    if (control.isConnected && !rebuilding) fn();
  };
  control.addEventListener("change", commit);
  // Text moved into a rebuilt box by renderInspector was set by code, so
  // leaving the box fires no change event. Commit it on blur if it differs
  // from what the box was built with or last committed; normally change has
  // fired first and there is nothing new.
  if (!(control instanceof HTMLTextAreaElement || (control instanceof HTMLInputElement && control.type !== "checkbox"))) return;
  const box = control;
  let committed: string | null = null;
  box.addEventListener("change", () => (committed = box.value));
  box.addEventListener("blur", () => {
    if (box.value === (committed ?? box.defaultValue)) return;
    committed = box.value;
    commit();
  });
}

/** usageLine says what an AI call used, e.g. "3 requests · 19.5K tokens · about $0.09". */
function usageLine(u: Usage | undefined): HTMLElement[] {
  if (!u || u.requests === 0) return [];
  const tokens = u.inputTokens + u.cacheReadTokens + u.cacheWriteTokens + u.outputTokens;
  const compact = new Intl.NumberFormat(undefined, { notation: "compact", maximumFractionDigits: 1 }).format(tokens);
  let cost: string;
  if (u.unpriced && u.costUSD === 0) cost = "cost unknown";
  else if (u.unpriced) cost = `at least $${u.costUSD.toFixed(2)}`;
  else if (u.costUSD < 0.005) cost = "under $0.01";
  else cost = `about $${u.costUSD.toFixed(2)}`;
  const title = `${u.inputTokens} input, ${u.cacheReadTokens} cache read, ${u.cacheWriteTokens} cache write, ${u.outputTokens} output tokens; estimated from list prices`;
  return [el("p", { class: "ai-usage", title }, `${u.requests} request${u.requests === 1 ? "" : "s"} · ${compact} tokens · ${cost}`)];
}

function clamp(n: number, lo: number, hi: number): number {
  return Math.max(lo, Math.min(hi, n));
}

function capitalize(s: string): string {
  return s.charAt(0).toUpperCase() + s.slice(1);
}

/** thisPlatform guesses which of the platforms this browser runs on. */
function thisPlatform(ids: string[]): string {
  const ua = navigator.userAgent;
  const arm = /arm|aarch64/i.test(ua);
  const guess = /Mac/.test(ua) ? "darwin-universal" : /Windows/.test(ua) ? (arm ? "windows-arm64" : "windows-amd64") : /Linux/.test(ua) ? (arm ? "linux-arm64" : "linux-amd64") : "";
  return ids.includes(guess) ? guess : ids[0];
}

/** exportNote says what to expect of an app for the platform. */
function exportNote(platform: string): string {
  const common = "The app starts from the stack's seed data and keeps changes on the computer it runs on. It has no editing, AI or email.";
  if (platform.startsWith("darwin")) return `${common} It isn't signed by Apple: the first time, right-click it and choose Open.`;
  if (platform.startsWith("windows")) return `${common} It isn't signed: if Windows warns, choose More info, then Run anyway. It needs WebView2 (part of Windows 10 and 11).`;
  return `${common} It needs GTK 4 and WebKitGTK 6.0 (for example: sudo apt install libgtk-4-1 libwebkitgtk-6.0-4).`;
}
