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
  parts: PartView[] | null;
  nav: NavItem[] | null;
}

export type ServerMsg =
  | { type: "view"; view: View }
  | { type: "notify"; message: string }
  | { type: "dialog"; id: number; kind: "ask" | "confirm"; prompt: string }
  | { type: "error"; message: string };

export type Direction = "next" | "previous" | "first" | "last";

export type ClientMsg =
  | { type: "click"; part: string }
  | { type: "change"; part: string; value: unknown }
  | { type: "go"; dir: Direction }
  | { type: "go"; card: string }
  | { type: "save" | "revert" | "new" | "delete" }
  | { type: "answer"; id: number; ok: boolean; value?: string };
