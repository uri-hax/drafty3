import { getUsersAPI } from "./api";
import { clientHeaders } from "./clientId";

export interface EnsureSessionResponse {
  idUser: number;
  idSession: number;
}

export async function ensureSession(): Promise<EnsureSessionResponse> {
  const res = await fetch(`${getUsersAPI()}/sessions`, {
    method: "POST",
    headers: clientHeaders(),
  });

  if (!res.ok) {
    throw new Error(`Failed to create/reuse session: ${res.status}`);
  }

  return (await res.json()) as EnsureSessionResponse;
}
