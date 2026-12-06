// Messages exchanged with the server. See internal/server/server.go and
// internal/runtime/view.go for the Go side.

export type FieldType = "text" | "number" | "boolean" | "date";

export interface FieldView {
  type: FieldType;
  enum?: string[];
  multiline?: boolean;
  required?: boolean;
}

export interface PartView {
  id: string;
  kind: string;
  label: string;
  row: number;
  col: number;
  span: number;
  height: number;
  visible: boolean;
  enabled: boolean;
  value: unknown;
  field?: FieldView;
  columns?: string[];
  owner: "card" | "background";
  bind?: string;
  hasScript: boolean;
  props?: Record<string, unknown>;
  rowClicks?: boolean; // a table whose script handles click
  /** Agents may press this button over MCP. */
  agents?: boolean;
}

export interface NavItem {
  id: string;
  name: string;
  kind: "card" | "records";
  current?: boolean;
}

export interface View {
  stack: string;
  title: string;
  kind: "card" | "record";
  background?: string;
  position: number;
  /** The record's key, as text; absent on a card or a new record. */
  key?: string;
  count: number;
  columns: number;
  dirty: boolean;
  new?: boolean;
  none?: boolean;
  card?: string;
  parts: PartView[] | null;
  nav: NavItem[] | null;
  fields: FieldInfo[] | null;
  backgroundInfo?: { name: string; source?: string; table?: string; path?: string; key?: string };
  sources: { name: string; kind: "postgres" | "rest" }[] | null;
  /** What the stack offers agents over MCP. */
  mcp: { records: "none" | "read" | "write"; actions: string[] | null };
  /** The stack's accent colour and default colour theme. */
  theme?: { accent?: string; mode: "system" | "light" | "dark" };
  /** The stack's email templates; only the editing tab gets them. */
  emails?: EmailTemplate[] | null;
  /** The stack's pictures ("assets/ship.svg"); only the editing tab gets them. */
  assets?: string[] | null;
}

export interface EmailTemplate {
  name: string;
  background?: string;
  subject: string;
  body: string;
}

export interface FieldInfo {
  name: string;
  type: FieldType;
  label?: string;
  enum?: string[];
  required?: boolean;
  multiline?: boolean;
}

export interface EditorState {
  available: boolean;
  ai: boolean;
  editing: boolean;
  by?: string;
  /** Platforms the stack can be exported for as a desktop app, when the server has players. */
  export?: { id: string; name: string }[];
}

export interface Diagnostic {
  file: string;
  line: number;
  col: number;
  severity: "error" | "warning";
  message: string;
}

export interface Outcome {
  result: { part?: string; card?: string; asset?: string };
  diagnostics: Diagnostic[] | null;
  reloadError?: string;
  undo?: string; // what undo would undo
  redo?: string;
  undid?: string; // what an undo just undid
  redid?: string;
}

export interface PartChanges {
  props?: Record<string, unknown>;
  kind?: string;
  label?: string;
  bind?: string;
  row?: number;
  col?: number;
  span?: number;
  height?: number;
  visible?: boolean;
  enabled?: boolean;
}

/** The authoring agent's proposed edits; see internal/ai/author.go. */
export interface Proposal {
  summary: string;
  ops: EditOp[] | null;
  changes: string[] | null;
  diagnostics: Diagnostic[] | null;
  usage?: Usage;
}

/** What an AI call used; see internal/ai/usage.go. */
export interface Usage {
  requests: number;
  inputTokens: number;
  cacheReadTokens: number;
  cacheWriteTokens: number;
  outputTokens: number;
  costUSD: number;
  unpriced?: boolean;
}

export interface AIResult {
  explanation?: string;
  usage?: Usage;
  fix?: { script: string; summary: string; usage?: Usage };
}

/** An edit operation; see internal/edit/edit.go. */
export interface EditOp {
  op?: string;
  card?: string;
  background?: string;
  part?: string;
  set?: PartChanges;
  script?: string;
  name?: string;
  field?: string;
  fieldSet?: { name?: string; type?: FieldType; label?: string; enum?: string[]; required?: boolean; multiline?: boolean };
  backgroundSet?: { name?: string; source?: string; table?: string; path?: string; key?: string };
  kind?: string;
  mcpSet?: { records?: "none" | "read" | "write"; actions?: string[] };
  emailSet?: { subject?: string; body?: string; background?: string };
  agents?: boolean;
  data?: string;
  themeSet?: { accent?: string; mode?: "system" | "light" | "dark" };
}

/** A card or record a search found. */
export interface SearchResult {
  card: string;
  key?: string;
  title: string;
  detail?: string;
}

export type ServerMsg =
  | { type: "view"; view: View }
  | { type: "notify"; message: string }
  | { type: "dialog"; id: number; kind: "ask" | "confirm"; prompt: string }
  | { type: "error"; message: string }
  | { type: "editor"; editor: EditorState }
  | { type: "edited"; outcome: Outcome }
  | { type: "script"; script: { path: string; text: string } }
  | { type: "aiStep"; message: string }
  | { type: "aiText"; message: string }
  | { type: "aiProposal"; proposal: Proposal | null }
  | { type: "results"; text: string; results: SearchResult[] | null }
  | { type: "download"; url: string; name: string }
  | { type: "aiPreview"; view: View; changed?: string[] }
  | ({ type: "aiResult" } & AIResult);

export type Direction = "next" | "previous" | "first" | "last";

export type ClientMsg =
  | { type: "click"; part: string; row?: number }
  | { type: "change"; part: string; value: unknown }
  | { type: "go"; dir: Direction }
  | { type: "go"; card: string; key?: string }
  | { type: "search"; text: string }
  | { type: "save" | "revert" | "new" | "delete" }
  | { type: "answer"; id: number; ok: boolean; value?: string }
  | { type: "editStart" | "editStop" | "undo" | "redo" }
  | { type: "edit" | "script"; op: EditOp }
  | { type: "aiAuthor"; request: string; focus: { card?: string; background?: string } }
  | { type: "aiCancel" | "aiDiscard" }
  | { type: "aiApply"; ops: EditOp[] }
  | { type: "exportApp"; platform: string }
  | { type: "aiScript"; mode: "explain" | "fix"; op: EditOp; text: string; instruction?: string };
