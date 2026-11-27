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
  count: number;
  columns: number;
  dirty: boolean;
  new?: boolean;
  none?: boolean;
  card?: string;
  parts: PartView[] | null;
  nav: NavItem[] | null;
  fields: { name: string; type: FieldType }[] | null;
}

export interface EditorState {
  available: boolean;
  editing: boolean;
  by?: string;
}

export interface Diagnostic {
  file: string;
  line: number;
  col: number;
  severity: "error" | "warning";
  message: string;
}

export interface Outcome {
  result: { part?: string; card?: string };
  diagnostics: Diagnostic[] | null;
  reloadError?: string;
}

export interface PartChanges {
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

/** An edit operation; see internal/edit/edit.go. */
export interface EditOp {
  op?: string;
  card?: string;
  background?: string;
  part?: string;
  set?: PartChanges;
  script?: string;
  name?: string;
}

export type ServerMsg =
  | { type: "view"; view: View }
  | { type: "notify"; message: string }
  | { type: "dialog"; id: number; kind: "ask" | "confirm"; prompt: string }
  | { type: "error"; message: string }
  | { type: "editor"; editor: EditorState }
  | { type: "edited"; outcome: Outcome }
  | { type: "script"; script: { path: string; text: string } };

export type Direction = "next" | "previous" | "first" | "last";

export type ClientMsg =
  | { type: "click"; part: string }
  | { type: "change"; part: string; value: unknown }
  | { type: "go"; dir: Direction }
  | { type: "go"; card: string }
  | { type: "save" | "revert" | "new" | "delete" }
  | { type: "answer"; id: number; ok: boolean; value?: string }
  | { type: "editStart" | "editStop" }
  | { type: "edit" | "script"; op: EditOp };
