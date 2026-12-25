// The API's wire types and a typed client. Times are RFC 3339 UTC; a time that never happened is
// "0001-01-01T00:00:00Z". The contract is backend/internal/api/api.go, the rows are backend/internal/store/model.go.

export type Song = {
  id: string;
  artistId: string;
  artist: string;
  title: string;
  // The versions that count ("Stand"); empty when there is none yet.
  lyricsId: string;
  styleId: string;
  takeId: string;
  createdAt: string;
  updatedAt: string;
};

export type Lyrics = {
  id: string;
  songId: string;
  // The version this one was rewritten from, to show what changed; empty for a first draft.
  baseId: string;
  // Section tags in square brackets on their own lines, sung lines between them.
  body: string;
  language: string;
  createdAt: string;
};

export type Style = {
  id: string;
  songId: string;
  // For the reader, in plain words.
  summary: string;
  // For the music model; shown only under "Details".
  caption: string;
  // 0, or empty for keyscale, where the model decides.
  bpm: number;
  keyscale: string;
  beats: number;
  seconds: number;
  createdAt: string;
};

export type TakeStatus = "queued" | "running" | "done" | "failed";

export type Take = {
  id: string;
  recordingId: string;
  songId: string;
  seed: number;
  status: TakeStatus;
  // How far a running take is: "plan", "music" or "polish", and 0 to 1 (0 where the stage cannot count).
  stage: string;
  fraction: number;
  // The music model's plan as JSON text ({bpm, keyscale, beats, seconds, language, caption}); empty until known.
  plan: string;
  seconds: number;
  // 1 kept, -1 dropped, 0 unrated.
  rating: number;
  // Why this take is shown first, in plain words; empty when there is nothing to say.
  reason: string;
  hasAudio: boolean;
  createdAt: string;
};

export type RecordingStatus =
  "queued" | "running" | "done" | "failed" | "cancelled";

export type Recording = {
  id: string;
  songId: string;
  lyricsId: string;
  styleId: string;
  status: RecordingStatus;
  createdAt: string;
  finishedAt: string;
  takes: Take[];
};

export type ItemKind =
  "user" | "assistant" | "names" | "lyrics" | "style" | "recording" | "note";

// One entry of a thread. For "lyrics", "style" and "recording" ref names the row to show. data is JSON text:
// "user" → {marks: Mark[]} or empty; "assistant" → {suggestions: string[]} (at most three next things to say) or
// empty; "names" → {what: "title" | "artist", names: string[]};
// "note" → {fix: string, marks?: Mark[]} (the message to send when the user accepts the proposed fix) or empty.
export type Item = {
  id: string;
  songId: string;
  seq: number;
  kind: ItemKind;
  text: string;
  ref: string;
  data: string;
  createdAt: string;
};

export type Exclusion = {
  id: string;
  // Empty holds for every song.
  songId: string;
  text: string;
  createdAt: string;
};

export type Thread = {
  song: Song;
  items: Item[];
  lyrics: Lyrics[];
  styles: Style[];
  recordings: Recording[];
  exclusions: Exclusion[];
  // True while an answer is being written or waits its turn.
  answering: boolean;
};

export type Mark = {
  kind: "line" | "moment";
  // The lyrics version or the take.
  ref: string;
  // Sung lines counted from 1, section tags not counted.
  line?: number;
  seconds?: number;
  // What the composer shows ("Strophe 2, Zeile 3").
  label: string;
};

export type Use =
  | { lyricsId: string }
  | { styleId: string }
  | { takeId: string }
  | { title: string };

export type Status = {
  worker: "ready" | "busy" | "loading" | "away";
  model: string;
  waiting: number;
};

// The server's own words for a failed request, or the status when it sent none. For the log: the interface shows
// its own text.
export class ApiError extends Error {
  constructor(
    readonly status: number,
    message: string,
  ) {
    super(message);
  }
}

async function request<T>(
  method: string,
  path: string,
  body?: unknown,
  signal?: AbortSignal,
): Promise<T> {
  const headers: Record<string, string> = { Accept: "application/json" };
  if (body !== undefined) headers["Content-Type"] = "application/json";
  const res = await fetch(path, {
    method,
    signal,
    headers,
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  if (!res.ok) {
    let message = `HTTP ${res.status}`;
    try {
      const failed: unknown = await res.json();
      if (
        typeof failed === "object" &&
        failed !== null &&
        "error" in failed &&
        typeof failed.error === "string"
      ) {
        message = failed.error;
      }
    } catch {
      // Not JSON (a proxy's page): the status stands.
    }
    throw new ApiError(res.status, message);
  }
  if (res.status === 202 || res.status === 204) return undefined as T;
  return (await res.json()) as T;
}

export function listSongs(signal?: AbortSignal): Promise<Song[]> {
  return request<Song[]>("GET", "/api/songs", undefined, signal);
}

// Starts a song from its first message; the conversation answers in the thread.
export function createSong(text: string, artist: string): Promise<Song> {
  return request<Song>("POST", "/api/songs", { text, artist });
}

export function getThread(
  songId: string,
  signal?: AbortSignal,
): Promise<Thread> {
  return request<Thread>("GET", `/api/songs/${songId}`, undefined, signal);
}

export function deleteSong(songId: string): Promise<void> {
  return request<void>("DELETE", `/api/songs/${songId}`);
}

export function say(
  songId: string,
  text: string,
  marks: Mark[] = [],
): Promise<void> {
  return request<void>("POST", `/api/songs/${songId}/messages`, {
    text,
    marks,
  });
}

// Takes a version over as the current one, or names the song.
export function use(songId: string, what: Use): Promise<Song> {
  return request<Song>("POST", `/api/songs/${songId}/use`, what);
}

// Stops the answer being written, or the song's recordings: never both.
export function cancel(
  songId: string,
  what: "answer" | "recording",
): Promise<void> {
  return request<void>("POST", `/api/songs/${songId}/cancel`, { what });
}

export function rate(takeId: string, rating: -1 | 0 | 1): Promise<void> {
  return request<void>("POST", `/api/takes/${takeId}/rating`, { rating });
}

export function getStatus(signal?: AbortSignal): Promise<Status> {
  return request<Status>("GET", "/api/status", undefined, signal);
}

export function audioUrl(takeId: string): string {
  return `/api/takes/${takeId}/audio`;
}

export function downloadUrl(takeId: string): string {
  return `/api/takes/${takeId}/download`;
}

// How long to wait before opening a stream again that the browser gave up on.
export const WATCH_RETRY_MS = 3000;

// Calls onChanged whenever the song's thread should be read again, and on every (re)connect, the first included:
// a change may have landed between reading the thread and the server subscribing the stream, or while the
// connection was down. A browser reconnects by itself only after a network error; an answer that is not a 200
// (a proxy's 502 while the app restarts) closes the stream for good, so it is opened again here. Returns the
// function that stops watching.
export function watch(songId: string, onChanged: () => void): () => void {
  let source: EventSource | undefined;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let stopped = false;
  const open = () => {
    source = new EventSource(`/api/songs/${songId}/events`);
    source.addEventListener("changed", onChanged);
    source.addEventListener("open", onChanged);
    source.addEventListener("error", () => {
      if (stopped || source?.readyState !== EventSource.CLOSED) return;
      timer = setTimeout(open, WATCH_RETRY_MS);
    });
  };
  open();
  return () => {
    stopped = true;
    clearTimeout(timer);
    source?.close();
  };
}
