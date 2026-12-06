// Elmsley browser client: connects to the server, draws views, and turns
// clicks, edits and keys into messages. All script logic runs on the server.

import type { ClientMsg, ServerMsg } from "./protocol";
import { Editor } from "./editor";
import { Renderer } from "./render";
import { GoTo, showShortcuts } from "./shortcuts";
import { applyTheme, chosenTheme } from "./theme";
import { dialog, toast } from "./ui";

let socket: WebSocket | null = null;
let retries = 0;

function send(m: ClientMsg): void {
  if (socket?.readyState === WebSocket.OPEN) socket.send(JSON.stringify(m));
  else toast("Not connected; trying again…", "error");
}

applyTheme(chosenTheme() ?? "system");
const renderer = new Renderer(document.getElementById("app")!, send);
const editor = new Editor(renderer, send);
const goTo = new GoTo(send);

function connect(): void {
  const url = new URL("ws", location.href);
  url.protocol = url.protocol === "https:" ? "wss:" : "ws:";
  const ws = new WebSocket(url);
  socket = ws;
  ws.addEventListener("open", () => {
    retries = 0;
    renderer.setConnected(true);
    editor.endPreview(); // the new connection has no AI run
    // A link like /#refund-request opens that card (or those records), and
    // /#refund-request/4 that record; after a reconnect, where the person was.
    goToHash();
    // ?edit opens straight into edit mode, on a screen wide enough for it.
    if (new URLSearchParams(location.search).has("edit")) {
      if (matchMedia("(max-width: 720px)").matches) toast("Editing needs a wider screen; open this page on a computer to edit.");
      else send({ type: "editStart" });
    }
  });
  ws.addEventListener("message", (e) => receive(JSON.parse(String(e.data)) as ServerMsg));
  ws.addEventListener("close", () => {
    if (socket !== ws) return;
    renderer.setConnected(false);
    const delay = Math.min(500 * 2 ** retries++, 10_000);
    setTimeout(connect, delay);
  });
}

// Following a link or editing the address to another #card goes there. (The
// client's own history.replaceState does not fire hashchange.)
window.addEventListener("hashchange", goToHash);

/** goToHash goes to the card, or record, the address names. */
function goToHash(): void {
  const hash = location.hash.slice(1);
  if (!hash) return;
  const [card, ...key] = hash.split("/");
  const m: ClientMsg = { type: "go", card: decodeURIComponent(card) };
  if (key.length) m.key = decodeURIComponent(key.join("/"));
  send(m);
}

function receive(m: ServerMsg): void {
  switch (m.type) {
    case "view": {
      // While the AI's work is previewed, the stack's own view waits.
      if (editor.holdView(m.view)) break;
      renderer.render(m.view);
      // Keep the address shareable: it names the current card or records.
      const current = m.view.nav?.find((n) => n.current);
      if (current) {
        const key = m.view.kind === "record" && m.view.key ? `/${encodeURIComponent(m.view.key)}` : "";
        history.replaceState(null, "", `#${encodeURIComponent(current.id)}${key}`);
      }
      break;
    }
    case "notify":
      toast(m.message);
      break;
    case "error":
      toast(m.message, "error");
      editor.onError();
      break;
    case "dialog":
      void dialog(m.kind, m.prompt).then((r) => send({ type: "answer", id: m.id, ok: r.ok, value: r.value }));
      break;
    case "editor":
      editor.setState(m.editor);
      break;
    case "edited":
      editor.onEdited(m.outcome);
      break;
    case "results":
      goTo.onResults(m.text, m.results ?? []);
      break;
    case "download":
      editor.onDownload(m.url, m.name);
      break;
    case "aiPreview":
      editor.onAIPreview(m.view, m.changed ?? []);
      break;
    case "script":
      editor.onScript(m.script);
      break;
    case "aiText":
      editor.onAIText(m.message);
      break;
    case "aiStep":
      editor.onAIStep(m.message);
      break;
    case "aiProposal":
      editor.onAIProposal(m.proposal);
      break;
    case "aiResult":
      editor.onAIResult(m);
      break;
  }
}

// Keyboard: ←/→ move between cards or records, ⌘S / Ctrl-S saves.
document.addEventListener("keydown", (e) => {
  const v = renderer.view;
  if (!v || document.querySelector("dialog[open]")) return;
  if ((e.metaKey || e.ctrlKey) && e.key === "s") {
    e.preventDefault();
    // Let the focused field send its change first.
    (document.activeElement as HTMLElement | null)?.blur();
    if (v.kind === "record") send({ type: "save" });
    return;
  }
  if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k") {
    e.preventDefault();
    goTo.open();
    return;
  }
  const target = e.target as HTMLElement;
  if (target.closest("input, textarea, select")) return;
  if (e.key === "?") {
    e.preventDefault();
    showShortcuts(editor.editing);
    return;
  }
  if (e.key === "/") {
    e.preventDefault();
    goTo.open();
    return;
  }
  if (editor.editing || target.closest("button") || e.metaKey || e.ctrlKey || e.altKey) return;
  if (e.key === "ArrowRight") send({ type: "go", dir: "next" });
  if (e.key === "ArrowLeft") send({ type: "go", dir: "previous" });
});

connect();
