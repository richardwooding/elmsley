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

/** toast shows a message briefly in the corner. */
export function toast(message: string, kind: "info" | "error" = "info"): void {
  if (!toastHost) {
    toastHost = el("div", { class: "toasts", role: "status", "aria-live": "polite" });
    document.body.append(toastHost);
  }
  // Errors interrupt; other messages wait their turn.
  const t = el("div", kind === "error" ? { class: "toast toast-error", role: "alert" } : { class: "toast toast-info" }, message);
  const remove = () => t.remove();
  t.addEventListener("click", remove);
  toastHost.append(t);
  setTimeout(remove, kind === "error" ? 8000 : 4000);
}

export interface DialogResult {
  ok: boolean;
  value?: string;
}

/** dialog asks a question (with a text box) or for confirmation, in a modal. */
export function dialog(kind: "ask" | "confirm", prompt: string): Promise<DialogResult> {
  return new Promise((resolve) => {
    const input = el("input", { type: "text", class: "dialog-input", "aria-label": prompt });
    const cancel = el("button", { type: "button", class: "btn" }, "Cancel");
    const ok = el("button", { type: "submit", class: "btn btn-primary" }, "OK");
    const form = el(
      "form",
      { method: "dialog" },
      el("p", { class: "dialog-prompt" }, prompt),
      ...(kind === "ask" ? [input] : []),
      el("div", { class: "dialog-actions" }, cancel, ok),
    );
    const d = el("dialog", { class: "dialog" }, form);
    let done = false;
    const finish = (result: DialogResult) => {
      if (done) return;
      done = true;
      d.close();
      d.remove();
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
    (kind === "ask" ? input : ok).focus();
  });
}
