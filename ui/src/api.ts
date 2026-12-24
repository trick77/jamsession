// The API's wire types and a typed client. Times are RFC 3339 UTC.

export type Song = {
  id: string;
  title: string;
  createdAt: string;
};

// The server's own words for a failed request, or the status when it sent
// none.
export class ApiError extends Error {
  constructor(
    readonly status: number,
    message: string,
  ) {
    super(message);
  }
}

async function getJSON<T>(path: string, signal?: AbortSignal): Promise<T> {
  const res = await fetch(path, {
    signal,
    headers: { Accept: "application/json" },
  });
  if (!res.ok) {
    let message = `HTTP ${res.status}`;
    try {
      const body: unknown = await res.json();
      if (
        typeof body === "object" &&
        body !== null &&
        "error" in body &&
        typeof body.error === "string"
      ) {
        message = body.error;
      }
    } catch {
      // Not JSON (a proxy's page): the status stands.
    }
    throw new ApiError(res.status, message);
  }
  return (await res.json()) as T;
}

export function listSongs(signal?: AbortSignal): Promise<Song[]> {
  return getJSON<Song[]>("/api/songs", signal);
}
