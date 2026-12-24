import type { ColumnConfig, ColumnData } from "../interfaces/ColumnData";

// builds a web search for one row's info. The dataset's yaml marks the columns that identify a row with
// `search: true` (say, a name and an organization); without any, the first column is used. The column
// being looked at is added, so the search asks about that piece of the row.
export function buildRowSearchQuery(
  row: ColumnData | undefined,
  schema: Record<string, ColumnConfig>,
  colKey: string
): string {
  if (!row) return "";

  const keys = Object.keys(schema);
  const marked = keys.filter((key) => schema[key]?.search);
  const identifying = marked.length > 0 ? marked : keys.slice(0, 1);

  const terms = identifying
    .map((key) => {
      const value = row[key];
      return (Array.isArray(value) ? value[0] : value)?.trim() ?? "";
    })
    .filter(Boolean)
    // quoted, so a multi-word name is searched as one phrase
    .map((value) => `"${value.replace(/"/g, "")}"`);

  if (terms.length === 0) return "";
  if (!identifying.includes(colKey)) terms.push(colKey);
  return terms.join(" ");
}

export const googleSearchUrl = (query: string) => `https://www.google.com/search?q=${encodeURIComponent(query)}`;
