// the random id this browser sends with every request so the backend can tell one person's
// interactions apart across visits without cookies (which browsers block across sites)
const STORAGE_KEY = "drafty_client_id";

let memoryId: string | null = null;

function newId(): string {
  if (typeof crypto !== "undefined" && typeof crypto.randomUUID === "function") {
    return crypto.randomUUID();
  }
  // fallback for browsers without randomUUID
  const bytes = new Uint8Array(16);
  crypto.getRandomValues(bytes);
  return Array.from(bytes, (b) => b.toString(16).padStart(2, "0")).join("");
}

// get the stored id, creating it on first use; if storage is blocked (e.g. some private windows)
// the id only lasts for this page visit
export function getClientId(): string {
  if (memoryId) {
    return memoryId;
  }

  try {
    const stored = localStorage.getItem(STORAGE_KEY);
    if (stored) {
      memoryId = stored;
      return stored;
    }
  } catch {
    // storage unavailable, fall through to a page-lifetime id
  }

  memoryId = newId();
  try {
    localStorage.setItem(STORAGE_KEY, memoryId);
  } catch {
    // storage unavailable, keep the in-memory id
  }
  return memoryId;
}

// headers to send with every API request
export function clientHeaders(): Record<string, string> {
  return {
    "Content-Type": "application/json",
    "X-Drafty-Client": getClientId(),
  };
}
