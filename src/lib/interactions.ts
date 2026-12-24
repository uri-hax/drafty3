import { getAPI } from "./api";
import { clientHeaders } from "./clientId";

// base POST call for anything that writes; resolves with the status and json so callers can show why
// something was refused
export async function postJSON<T>(
  url: string,
  data?: Record<string, any>
): Promise<{ ok: boolean; status: number; body: T }> {
  const res = await fetch(url, {
    method: "POST",
    // the client id header identifies this browser
    headers: clientHeaders(),
    body: JSON.stringify(data ?? {}),
  });

  let body = null as unknown as T;
  try {
    body = (await res.json()) as T;
  } catch {
    // an empty or non-json response has nothing to add
  }
  return { ok: res.ok, status: res.status, body };
}

// log something a person did that doesn't change data; a logging failure must never interrupt them
export function logInteraction(
  type: "visit" | "click" | "search" | "sort" | "web_search" | "ai_request" | "edit_cancel",
  fields: { idRow?: number; idColumn?: number; details?: Record<string, any> } = {}
) {
  postJSON(`${getAPI()}/interactions`, { type, ...fields }).catch((err) => {
    console.error("Network error recording interaction:", err);
  });
}

// cell click
export function recordCellClick(idColumn: number, idRow: number, cellValue: string) {
  logInteraction("click", { idRow, idColumn, details: { value: cellValue } });
}

// column search
export function recordColumnSearch(
  idColumn: number,
  value: string,
  matchedValues: string[],
  isPartial: boolean,
  isMulti: boolean,
  isFromURL: boolean
) {
  logInteraction("search", {
    idColumn,
    details: {
      value,
      // the request size is limited, and a short search can match thousands of values
      matched: matchedValues.slice(0, 200),
      matchedCount: matchedValues.length,
      isPartial,
      isMulti,
      isFromURL,
    },
  });
}

// a web search for a row's info, opened from the cell panel
export function recordWebSearch(idRow: number, idColumn: number, query: string) {
  logInteraction("web_search", { idRow, idColumn, details: { engine: "google", query } });
}

// how much a person wants an AI assistant to do on its own, from least to most
export type AIAutonomy = "answer" | "suggest" | "act_undoable" | "autonomous";

// someone opened the Ask AI placeholder: a measure of interest before the assistant exists
export function recordAIRequest(idRow: number, idColumn: number) {
  logInteraction("ai_request", { idRow, idColumn });
}

// their answers about how an AI assistant should work here; awaited, so the panel can say if it failed
export function postAIWish(
  idRow: number,
  idColumn: number,
  details: { want: string; autonomy?: AIAutonomy; why: string; edit: string }
) {
  return postJSON<{ error?: string }>(`${getAPI()}/interactions`, { type: "ai_wish", idRow, idColumn, details });
}

// what a change in the cell panel would have done
export type ChangeSummary = {
  action: "set" | "clear" | "add" | "remove" | "replace";
  value?: string;
  from?: string;
};

// a change was started but never confirmed: cancelled, replaced by another click, or left when the panel
// closed. How often this happens measures near-mistakes
export function recordEditCancel(
  idRow: number,
  idColumn: number,
  change: ChangeSummary,
  reason: "cancel" | "replaced" | "closed"
) {
  logInteraction("edit_cancel", { idRow, idColumn, details: { ...change, reason } });
}

// column sort
export function recordSort(idColumn: number, dir: "asc" | "desc") {
  logInteraction("sort", { idColumn, details: { dir } });
}

// row add: values are keyed by column id
export function createRow(values: Record<number, string[]>) {
  return postJSON<{ idRow?: number; error?: string }>(`${getAPI()}/rows`, { values });
}

// row delete
export function deleteRow(idRow: number, comment: string) {
  return postJSON<{ idRow?: number; error?: string }>(`${getAPI()}/rows/${idRow}/delete`, { comment });
}
