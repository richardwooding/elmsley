// Elmsley browser client: connects to the server, draws views, and turns
// clicks, edits and keys into messages. All script logic runs on the server.

import type { ClientMsg, ServerMsg } from "./protocol";
import { Editor } from "./editor";
import { Renderer } from "./render";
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

function connect(): void {
  const url = new URL("ws", location.href);
  url.protocol = url.protocol === "https:" ? "wss:" : "ws:";
  const ws = new WebSocket(url);
  socket = ws;
  ws.addEventListener("open", () => {
    retries = 0;
    renderer.setStatus("");
    // A link like /#refund-request opens that card (or those records).
    const target = decodeURIComponent(location.hash.slice(1));
    if (target) send({ type: "go", card: target });
    // ?edit opens straight into edit mode.
    if (new URLSearchParams(location.search).has("edit")) send({ type: "editStart" });
  });
  ws.addEventListener("message", (e) => receive(JSON.parse(String(e.data)) as ServerMsg));
  ws.addEventListener("close", () => {
    if (socket !== ws) return;
    renderer.setStatus("Connection lost. Reconnecting…");
    const delay = Math.min(500 * 2 ** retries++, 10_000);
    setTimeout(connect, delay);
  });
}

// Following a link or editing the address to another #card goes there. (The
// client's own history.replaceState does not fire hashchange.)
window.addEventListener("hashchange", () => {
  const target = decodeURIComponent(location.hash.slice(1));
  if (target) send({ type: "go", card: target });
});

function receive(m: ServerMsg): void {
  switch (m.type) {
    case "view": {
      renderer.render(m.view);
      // Keep the address shareable: it names the current card or records.
      const current = m.view.nav?.find((n) => n.current);
      if (current) history.replaceState(null, "", `#${encodeURIComponent(current.id)}`);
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
  const target = e.target as HTMLElement;
  if (editor.editing || target.closest("input, textarea, select, button") || e.metaKey || e.ctrlKey || e.altKey) return;
  if (e.key === "ArrowRight") send({ type: "go", dir: "next" });
  if (e.key === "ArrowLeft") send({ type: "go", dir: "previous" });
});

connect();
