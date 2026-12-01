// Keyboard help (?) and Go to (/ or Ctrl/⌘K): a search for a card, or a
// record by its key or text, answered by the server.

import type { ClientMsg, SearchResult } from "./protocol";
import { el } from "./ui";

type Send = (m: ClientMsg) => void;

const mod = /Mac|iPhone|iPad/.test(navigator.platform) ? "⌘" : "Ctrl+";

/** SHORTCUTS are the keys the help lists: [keys, what they do]. */
const SHORTCUTS: [string, string][] = [
  ["?", "Show these shortcuts"],
  [`/ or ${mod}K`, "Go to a card or record"],
  ["← →", "Previous or next card or record"],
  [`${mod}S`, "Save the record"],
  ["Esc", "Close a dialog or menu"],
];
const EDITING: [string, string][] = [
  ["Arrow keys", "Move the selected part"],
  ["Shift + arrow keys", "Resize it"],
  ["Delete", "Delete it"],
  [`${mod}Z, ${mod}Shift+Z`, "Undo, redo"],
];

/** modal opens a dialog with a title and body, closed by Close or Esc, and
 *  gives focus back when it closes. */
function modal(title: string, body: HTMLElement[], cls = ""): HTMLDialogElement {
  const before = document.activeElement instanceof HTMLElement ? document.activeElement : null;
  const close = el("button", { type: "button", class: "btn" }, "Close");
  const id = `modal-${Math.random().toString(36).slice(2)}`;
  const d = el("dialog", { class: `dialog ${cls}`, "aria-labelledby": id }, el("h2", { class: "dialog-title", id }, title), ...body, el("div", { class: "dialog-actions" }, close));
  close.addEventListener("click", () => d.close());
  d.addEventListener("close", () => {
    d.remove();
    if (before?.isConnected) before.focus();
  });
  document.body.append(d);
  d.showModal();
  return d;
}

/** showShortcuts lists the keyboard shortcuts. */
export function showShortcuts(editing: boolean): void {
  const table = (rows: [string, string][]) =>
    el("table", { class: "keys" }, el("tbody", {}, ...rows.map(([k, what]) => el("tr", {}, el("th", { scope: "row" }, el("kbd", {}, k)), el("td", {}, what)))));
  const body: HTMLElement[] = [table(SHORTCUTS)];
  if (editing) body.push(el("h3", { class: "insp-sub" }, "While editing"), table(EDITING));
  modal("Keyboard shortcuts", body);
}

/** GoTo is the Go to dialog: type to search, then pick a result. */
export class GoTo {
  private list: HTMLElement | null = null;
  private input: HTMLInputElement | null = null;
  private dialog: HTMLDialogElement | null = null;
  private timer = 0;
  private results: SearchResult[] = [];
  private active = 0;

  constructor(private readonly send: Send) {}

  get isOpen(): boolean {
    return this.dialog?.open ?? false;
  }

  open(): void {
    if (this.isOpen) return;
    const input = el("input", { type: "search", class: "dialog-input", placeholder: "A card, a record's key, or any text in it", "aria-label": "Go to", role: "combobox", "aria-expanded": "true", "aria-controls": "goto-results", autocomplete: "off" });
    const list = el("ul", { class: "goto-results", id: "goto-results", role: "listbox", "aria-label": "Results" });
    const status = el("p", { class: "insp-note goto-status", role: "status" });
    this.input = input;
    this.list = list;
    this.results = [];
    this.dialog = modal("Go to", [input, status, list], "dialog-wide");
    this.dialog.addEventListener("close", () => {
      this.dialog = null;
      clearTimeout(this.timer);
    });
    input.addEventListener("input", () => {
      clearTimeout(this.timer);
      const text = input.value.trim();
      if (!text) {
        this.show([], "");
        return;
      }
      // Ask once typing pauses.
      this.timer = window.setTimeout(() => this.send({ type: "search", text }), 150);
    });
    input.addEventListener("keydown", (e) => {
      if (e.key === "ArrowDown" || e.key === "ArrowUp") {
        e.preventDefault();
        this.select(this.active + (e.key === "ArrowDown" ? 1 : -1));
      } else if (e.key === "Enter") {
        e.preventDefault();
        if (this.results[this.active]) this.go(this.results[this.active]);
      }
    });
    // Focus after the key that opened this, so its "/" isn't typed in.
    setTimeout(() => input.focus());
  }

  /** onResults shows the server's answer, if it is for what is typed now. */
  onResults(text: string, results: SearchResult[]): void {
    if (!this.isOpen || this.input?.value.trim() !== text) return;
    this.show(results, text);
  }

  private show(results: SearchResult[], text: string): void {
    this.results = results;
    const status = this.dialog?.querySelector(".goto-status");
    if (status) status.textContent = text === "" ? "" : results.length === 0 ? `Nothing matches "${text}"` : `${results.length} ${results.length === 1 ? "match" : "matches"}`;
    this.list?.replaceChildren(
      ...results.map((r, i) => {
        const li = el("li", { role: "option", id: `goto-${i}`, class: "goto-result" }, el("span", { class: "goto-title" }, r.title), el("span", { class: "goto-detail" }, r.detail ?? ""));
        li.addEventListener("click", () => this.go(r));
        li.addEventListener("pointermove", () => this.select(i));
        return li;
      }),
    );
    this.select(0);
  }

  private select(i: number): void {
    if (this.results.length === 0) {
      this.input?.removeAttribute("aria-activedescendant");
      return;
    }
    this.active = (i + this.results.length) % this.results.length;
    this.list?.querySelectorAll(".goto-result").forEach((li, k) => li.setAttribute("aria-selected", String(k === this.active)));
    this.input?.setAttribute("aria-activedescendant", `goto-${this.active}`);
    this.list?.querySelector(`#goto-${this.active}`)?.scrollIntoView({ block: "nearest" });
  }

  private go(r: SearchResult): void {
    this.dialog?.close();
    const m: ClientMsg = { type: "go", card: r.card };
    if (r.key) m.key = r.key;
    this.send(m);
  }
}
