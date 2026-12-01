// Small DOM helpers, toasts and dialogs.

/** el creates an element with attributes and children. Text is never parsed as HTML. */
export function el<K extends keyof HTMLElementTagNameMap>(
  tag: K,
  attrs: Record<string, string> = {},
  ...children: (Node | string)[]
): HTMLElementTagNameMap[K] {
  const node = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs)) node.setAttribute(k, v);
  node.append(...children);
  return node;
}

let toastHost: HTMLElement | null = null;

/** toast shows a message in the corner. Information goes after a few
 *  seconds; an error stays until closed. Several stack up, newest last. */
export function toast(message: string, kind: "info" | "error" = "info"): void {
  if (!toastHost) {
    toastHost = el("div", { class: "toasts", role: "status", "aria-live": "polite" });
    document.body.append(toastHost);
  }
  // Errors interrupt; other messages wait their turn.
  const t = el("div", kind === "error" ? { class: "toast toast-error", role: "alert" } : { class: "toast toast-info" }, el("span", { class: "toast-text" }, message));
  const close = el("button", { type: "button", class: "toast-close", "aria-label": "Dismiss" }, "×");
  const remove = () => t.remove();
  close.addEventListener("click", remove);
  t.append(close);
  toastHost.append(t);
  if (kind === "info") setTimeout(remove, 5000);
  // Keep the pile short: the oldest errors go once there are four.
  const errors = toastHost.querySelectorAll(".toast-error");
  for (let i = 0; i < errors.length - 4; i++) errors[i].remove();
}

export interface DialogResult {
  ok: boolean;
  value?: string;
}

export interface DialogOptions {
  title?: string; // a heading above the prompt
  ok?: string; // the confirming button's words; default OK
  danger?: boolean; // the action can't be undone: the button says so in red
}

/** dialog asks a question (with a text box) or for confirmation, in a modal.
 *  Focus stays inside it, and goes back where it was when it closes. */
export function dialog(kind: "ask" | "confirm", prompt: string, opts: DialogOptions = {}): Promise<DialogResult> {
  return new Promise((resolve) => {
    const before = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    const input = el("input", { type: "text", class: "dialog-input", "aria-label": prompt });
    const cancel = el("button", { type: "button", class: "btn" }, "Cancel");
    const ok = el("button", { type: "submit", class: opts.danger ? "btn btn-danger-fill" : "btn btn-primary" }, opts.ok ?? "OK");
    const titleID = `dialog-title-${++dialogs}`;
    const form = el(
      "form",
      { method: "dialog" },
      ...(opts.title ? [el("h2", { class: "dialog-title", id: titleID }, opts.title)] : []),
      el("p", { class: "dialog-prompt" }, prompt),
      ...(kind === "ask" ? [input] : []),
      el("div", { class: "dialog-actions" }, cancel, ok),
    );
    const d = el("dialog", opts.title ? { class: "dialog", "aria-labelledby": titleID } : { class: "dialog", "aria-label": prompt }, form);
    let done = false;
    const finish = (result: DialogResult) => {
      if (done) return;
      done = true;
      d.close();
      d.remove();
      if (before?.isConnected) before.focus();
      resolve(result);
    };
    form.addEventListener("submit", (e) => {
      e.preventDefault();
      finish(kind === "ask" ? { ok: true, value: input.value } : { ok: true });
    });
    cancel.addEventListener("click", () => finish({ ok: false }));
    d.addEventListener("cancel", (e) => {
      e.preventDefault();
      finish({ ok: false });
    });
    document.body.append(d);
    d.showModal();
    // A destructive confirmation starts on Cancel, so Enter doesn't delete.
    (kind === "ask" ? input : opts.danger ? cancel : ok).focus();
  });
}

let dialogs = 0;

/** confirmDanger asks before something that can't be undone. */
export async function confirmDanger(title: string, prompt: string, okLabel: string): Promise<boolean> {
  return (await dialog("confirm", prompt, { title, ok: okLabel, danger: true })).ok;
}
