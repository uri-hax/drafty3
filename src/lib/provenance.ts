import { getAPI } from "./api";

// who or what first entered a value, as the server reports it. A person is never identified.
export type Provenance = {
  kind: "person" | "agent" | "imported" | "system" | "unknown";
  name?: string; // an agent's or system user's name, e.g. flagger-v1
  since?: string; // when the value was first entered
};

// says in words who added a value; every kind reads the same way, so none carries more weight
export function describeProvenance(p?: Provenance): string {
  const who = (() => {
    switch (p?.kind) {
      case "person":
        return "a person";
      case "agent":
        return `AI agent ${p.name ?? ""}`.trim();
      case "imported":
        return "imported from an earlier Drafty";
      case "system":
        return p.name ?? "the system";
      default:
        return "unknown";
    }
  })();
  const date = p?.since ? new Date(p.since) : null;
  const when =
    date && !isNaN(date.getTime())
      ? date.toLocaleDateString("en-US", { year: "numeric", month: "short", day: "numeric" })
      : "";
  return when ? `${who} · ${when}` : who;
}

// the contributor kinds the grid marks; imported values are the unmarked baseline
export type MarkedKind = "person" | "agent" | "system";

// Material icon shapes (24x24), the same set as the panel's icons, so the grid, the key, and the panel match
export const kindIconPaths: Record<MarkedKind, string> = {
  person:
    "M12 5.9c1.16 0 2.1.94 2.1 2.1s-.94 2.1-2.1 2.1S9.9 9.16 9.9 8s.94-2.1 2.1-2.1m0 9c2.97 0 6.1 1.46 6.1 2.1v1.1H5.9V17c0-.64 3.13-2.1 6.1-2.1M12 4C9.79 4 8 5.79 8 8s1.79 4 4 4 4-1.79 4-4-1.79-4-4-4m0 9c-2.67 0-8 1.34-8 4v3h16v-3c0-2.66-5.33-4-8-4",
  agent:
    "M20 9V7c0-1.1-.9-2-2-2h-3c0-1.66-1.34-3-3-3S9 3.34 9 5H6c-1.1 0-2 .9-2 2v2c-1.66 0-3 1.34-3 3s1.34 3 3 3v4c0 1.1.9 2 2 2h12c1.1 0 2-.9 2-2v-4c1.66 0 3-1.34 3-3s-1.34-3-3-3m-2 10H6V7h12zm-9-6c-.83 0-1.5-.67-1.5-1.5S8.17 10 9 10s1.5.67 1.5 1.5S9.83 13 9 13m7.5-1.5c0 .83-.67 1.5-1.5 1.5s-1.5-.67-1.5-1.5.67-1.5 1.5-1.5 1.5.67 1.5 1.5M8 15h8v2H8z",
  system:
    "M19.43 12.98c.04-.32.07-.64.07-.98s-.03-.66-.07-.98l2.11-1.65c.19-.15.24-.42.12-.64l-2-3.46c-.09-.16-.26-.25-.44-.25-.06 0-.12.01-.17.03l-2.49 1c-.52-.4-1.08-.73-1.69-.98l-.38-2.65C14.46 2.18 14.25 2 14 2h-4c-.25 0-.46.18-.49.42l-.38 2.65c-.61.25-1.17.59-1.69.98l-2.49-1q-.09-.03-.18-.03c-.17 0-.34.09-.43.25l-2 3.46c-.13.22-.07.49.12.64l2.11 1.65c-.04.32-.07.65-.07.98s.03.66.07.98l-2.11 1.65c-.19.15-.24.42-.12.64l2 3.46c.09.16.26.25.44.25.06 0 .12-.01.17-.03l2.49-1c.52.4 1.08.73 1.69.98l.38 2.65c.03.24.24.42.49.42h4c.25 0 .46-.18.49-.42l.38-2.65c.61-.25 1.17-.59 1.69-.98l2.49 1q.09.03.18.03c.17 0 .34-.09.43-.25l2-3.46c.12-.22.07-.49-.12-.64zm-1.98-1.71c.04.31.05.52.05.73s-.02.43-.05.73l-.14 1.13.89.7 1.08.84-.7 1.21-1.27-.51-1.04-.42-.9.68c-.43.32-.84.56-1.25.73l-1.06.43-.16 1.13-.2 1.35h-1.4l-.19-1.35-.16-1.13-1.06-.43c-.43-.18-.83-.41-1.23-.71l-.91-.7-1.06.43-1.27.51-.7-1.21 1.08-.84.89-.7-.14-1.13c-.03-.31-.05-.54-.05-.74s.02-.43.05-.73l.14-1.13-.89-.7-1.08-.84.7-1.21 1.27.51 1.04.42.9-.68c.43-.32.84-.56 1.25-.73l1.06-.43.16-1.13.2-1.35h1.39l.19 1.35.16 1.13 1.06.43c.43.18.83.41 1.23.71l.91.7 1.06-.43 1.27-.51.7 1.21-1.07.85-.89.7zM12 8c-2.21 0-4 1.79-4 4s1.79 4 4 4 4-1.79 4-4-1.79-4-4-4m0 6c-1.1 0-2-.9-2-2s.9-2 2-2 2 .9 2 2-.9 2-2 2",
};

export const kindLabels: Record<MarkedKind, string> = { person: "Person", agent: "AI", system: "Admin" };

// marked cells keyed by `${idRow}:${column}`, with the kinds of contributor behind their current values
export type GridProvenance = Map<string, MarkedKind[]>;

export const provenanceKey = (idRow: unknown, column: string) => `${idRow}:${column}`;

export async function getGridProvenance(): Promise<GridProvenance> {
  const res = await fetch(`${getAPI()}/provenance`);
  if (!res.ok) throw new Error(`provenance: ${res.status}`);
  const cells = (await res.json()) as { idRow: number; column: string; kinds: MarkedKind[] }[];
  return new Map(cells.map((c) => [provenanceKey(c.idRow, c.column), c.kinds]));
}
