import type { Provenance } from "./provenance";
import { getAPI } from "./api";
import { postJSON } from "./interactions";

export type ColumnInfo = {
  idColumn: number;
  name: string;
  isMultiValue: number;
  isListOnly: number;
};

export type ValueLine = {
  idCellValue: number;
  value: string;
  isAllowed: boolean;
  addedBy?: Provenance; // missing on values shown from the csv while the backend is down
  madeCurrentBy?: Provenance; // who switched the cell back to it, when that's someone else
};

// who the person raising a flag wants to review it: always their own choice, never a default
export type Reviewer = "human" | "ai" | "either";

export type FlagInfo = {
  idFlag: number;
  idRow: number;
  idColumn?: number;
  idCellValue?: number;
  reason: string;
  issueUrl?: string;
};

// everything the cell panel shows
export type CellInfo = {
  idRow: number;
  idColumn: number;
  current: ValueLine[];
  earlier: ValueLine[];
  flags: FlagInfo[];
};

// the current state of a row changed since the csv was last built
export type ChangedRow = {
  idRow: number;
  active: boolean;
  cells: Record<string, string[]>;
};

// one change to one value; see editRequest in the backend for what each combination means
export type EditBody = {
  idRow: number;
  idColumn: number;
  value?: string;
  target?: number;
  remove?: boolean;
  seen?: string;
  undoOf?: number;
};

export type EditResponse = {
  changed?: boolean;
  idEdit?: number;
  cell?: CellInfo;
  error?: string;
};

async function getJSON<T>(url: string): Promise<T> {
  const res = await fetch(url);
  if (!res.ok) {
    throw new Error(`GET ${url}: ${res.status}`);
  }
  return (await res.json()) as T;
}

export const getColumns = () => getJSON<ColumnInfo[]>(`${getAPI()}/columns`);

// a list-only column's allowed values, or the values in use as suggestions
export const getColumnValues = (idColumn: number) =>
  getJSON<{ isListOnly: boolean; values: string[] }>(`${getAPI()}/columns/${idColumn}/values`);

export const getCell = (idRow: number, idColumn: number) =>
  getJSON<CellInfo>(`${getAPI()}/cells/${idRow}/${idColumn}`);

export const getChanges = () => getJSON<ChangedRow[]>(`${getAPI()}/changes`);

export const postEdit = (body: EditBody) => postJSON<EditResponse>(`${getAPI()}/edits`, body);

export const postFlag = (body: {
  idRow: number;
  idColumn?: number;
  idCellValue?: number;
  reason: string;
  source?: string;
  reviewer: Reviewer;
}) => postJSON<FlagInfo & { error?: string }>(`${getAPI()}/flags`, body);
