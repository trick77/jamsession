// The API's wire types and a typed client. Times are RFC 3339 UTC; a time that never happened is
// "0001-01-01T00:00:00Z". The contract is backend/internal/api/api.go, the rows are backend/internal/store/model.go.
import { audioType } from "./audio";

// Who a song is by. The four texts are prose for the reader; an empty one has not been written yet.
export type Artist = {
  id: string;
  name: string;
  // How their music sounds.
  sound: string;
  // What their covers look like.
  look: string;
  // How their lyrics speak.
  voice: string;
  // What has worked for them before.
  proven: string;
  // The page colour (0 to 359) while a song of theirs has no cover; -1 for none chosen.
  hue: number;
  createdAt: string;
  updatedAt: string;
};

export type Album = {
  id: string;
  artistId: string;
  title: string;
  createdAt: string;
};

export type Song = {
  id: string;
  artistId: string;
  artist: string;
  // Empty when the song is on no album.
  albumId: string;
  album: string;
  // The song's place on its album, from 1; 0 for none.
  track: number;
  title: string;
  // The versions that count ("Stand"); empty when there is none yet.
  lyricsId: string;
  styleId: string;
  takeId: string;
  coverId: string;
  // The tune new recordings follow, always a ready one; empty for none.
  tuneId: string;
  // The page colour: the current cover's, else the artist's; -1 for neither.
  hue: number;
  createdAt: string;
  updatedAt: string;
};

// An artist with everything their page shows.
export type ArtistPage = {
  artist: Artist;
  albums: Album[];
  songs: Song[];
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
  // For the downloaded file's tag; empty for an older style.
  genre: string;
  // 0, or empty for keyscale, where the model decides.
  bpm: number;
  keyscale: string;
  beats: number;
  seconds: number;
  // The style sheet this version was written from; empty for none.
  sheetId: string;
  createdAt: string;
};

export type CoverStatus =
  "queued" | "running" | "done" | "failed" | "cancelled";

// One version of a song's picture.
export type Cover = {
  id: string;
  songId: string;
  // The version this one was edited from; empty for a new picture.
  baseId: string;
  // What the picture shows, for the reader.
  summary: string;
  // What the image model was given; shown only under "Details".
  prompt: string;
  // What the picture should spell; empty for a picture without writing.
  lettering: string;
  // What a second look found written on the finished picture; differs from lettering when it was misspelt.
  read: string;
  model: string;
  status: CoverStatus;
  hasImage: boolean;
  // The picture's main colour (0 to 359); -1 until it was looked at.
  hue: number;
  costNanoUsd: number;
  createdAt: string;
};

export type TuneStatus = "listening" | "ready" | "failed" | "cancelled";

// A recording of an existing song the user dropped: new recordings follow its melody.
export type Tune = {
  id: string;
  songId: string;
  // The file's name.
  name: string;
  status: TuneStatus;
  hasScore: boolean;
  // 0, or empty for keyscale, until it is ready and where the listening could not tell.
  bpm: number;
  keyscale: string;
  beats: number;
  seconds: number;
  // How many octaves higher (or, below 0, lower) than in the file it is sung: -2 to 2.
  octaves: number;
  createdAt: string;
};

// A page a style sheet was written from.
export type Source = {
  title: string;
  url: string;
};

// A reference: how a named song, artist or genre sounds, and for a song its words once they were looked up.
// References belong to all songs.
export type Sheet = {
  id: string;
  // The song it was first looked up for; empty once that song is gone.
  songId: string;
  // "artist", "song" or "genre"; empty for one from before kinds were kept.
  kind: string;
  // What was looked up, as the reader would say it.
  name: string;
  // The sound for the reader; empty while only the words were looked up.
  summary: string;
  // The same for the writing model; shown only under "Details".
  traits: string;
  // Whether the writing model knew it well enough to describe it. The sources are the pages it was read up on
  // instead; none for one written from what the model knows.
  known: boolean;
  sources: Source[];
  // The words of a song that exists and the page they came from; empty while not looked up.
  lyrics: string;
  lyricsSource: string;
  // Pinned to the start page.
  saved: boolean;
  // How many songs have a style written from it.
  songs: number;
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
  // How far the listening for the lines is; empty when it was never asked for.
  align: Align;
  // What the listening found, in the order of the text; empty until it is done.
  lines: Line[];
  // The share of the text's lines the take sings, and the share of its sung words that are not in the text: 0 to
  // 1, -1 while unknown.
  fidelity: number;
  extra: number;
  hasAudio: boolean;
  createdAt: string;
};

export type Align = "" | "queued" | "running" | "done" | "failed";

// One line of the text as a take sings it.
export type Line = {
  // The line's number in the lyrics text, from 0, headings and blank lines counted.
  index: number;
  text: string;
  // The heading the line stands under ("Verse 1").
  section: string;
  // A line in parentheses, sung behind the lead.
  backing: boolean;
  // "unsure" was placed on weak evidence; "unsung" is not in the take.
  state: "sure" | "unsure" | "unsung";
  // Seconds into the take; both 0 for an unsung line.
  start: number;
  end: number;
};

export type RecordingStatus =
  "queued" | "running" | "done" | "failed" | "cancelled";

export type Recording = {
  id: string;
  songId: string;
  lyricsId: string;
  styleId: string;
  // The tune it follows; empty for none. While that one is still listened to, the recording waits for it.
  tuneId: string;
  // The tune's octaves as they were when it started; 0 while it is queued.
  tuneOctaves: number;
  status: RecordingStatus;
  createdAt: string;
  finishedAt: string;
  // A recording "from here on" keeps keepSeconds of that take's beginning and records the rest again; empty and 0
  // for a recording from scratch.
  sourceTakeId: string;
  keepSeconds: number;
  takes: Take[];
};

export type ItemKind =
  | "user"
  | "assistant"
  | "names"
  | "lyrics"
  | "style"
  | "recording"
  | "note"
  | "cover"
  | "sheet"
  | "tune";

// One entry of a thread. For "lyrics", "style", "recording", "cover", "sheet" and "tune" ref names the row to
// show. data is JSON text:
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
  covers: Cover[];
  // In the order they were dropped, whatever became of them.
  tunes: Tune[];
  // The style sheets the thread's cards show.
  sheets: Sheet[];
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
  | { coverId: string }
  | { tuneId: string }
  // Takes the tune off the song.
  | { noTune: true }
  | { title: string };

export type Status = {
  worker: "ready" | "busy" | "loading" | "away";
  model: string;
  waiting: number;
  // Whether the worker can listen to tunes right now; false while it is away, too.
  tunes: boolean;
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

async function failureOf(res: Response): Promise<ApiError> {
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
  return new ApiError(res.status, message);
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
  if (!res.ok) throw await failureOf(res);
  if (res.status === 202 || res.status === 204) return undefined as T;
  return (await res.json()) as T;
}

export function listSongs(signal?: AbortSignal): Promise<Song[]> {
  return request<Song[]>("GET", "/api/songs", undefined, signal);
}

// Starts a song from its first message; the conversation answers in the thread. With tune the file of one follows
// right after (dropTune), and the first recording waits for it.
export function createSong(
  text: string,
  artist: string,
  tune = false,
): Promise<Song> {
  return request<Song>("POST", "/api/songs", {
    text,
    artist,
    ...(tune && { tune }),
  });
}

// Gives the song a recording whose tune it should follow; the thread shows what comes of it. Refused with 413 when
// the file is too large, with 415 when it is not audio, with 400 when it broke off on the way, and with 409 when
// the song's waiting for it was cancelled meanwhile.
export async function dropTune(
  songId: string,
  file: File,
  signal?: AbortSignal,
): Promise<void> {
  const res = await fetch(`/api/songs/${songId}/tune`, {
    method: "POST",
    signal,
    headers: {
      Accept: "application/json",
      "Content-Type": audioType(file),
      "X-File-Name": encodeURIComponent(file.name),
    },
    body: file,
  });
  if (!res.ok) throw await failureOf(res);
}

// Has the song's current tune sung higher or lower than in its file. 409 when the song has none.
export function setOctaves(songId: string, octaves: number): Promise<Tune> {
  return request<Tune>("POST", `/api/songs/${songId}/tune/octaves`, {
    octaves,
  });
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

// Stops the answer being written, the song's recordings, its covers or the listening to its tunes: only the one
// named. With a tuneId only that tune, without one also the file the song still waits for. Recordings that waited
// for the tune then follow the song's current one, or none.
export function cancel(
  songId: string,
  what: "answer" | "recording" | "cover" | "tune",
  tuneId?: string,
): Promise<void> {
  return request<void>("POST", `/api/songs/${songId}/cancel`, { what, tuneId });
}

export function artists(signal?: AbortSignal): Promise<Artist[]> {
  return request<Artist[]>("GET", "/api/artists", undefined, signal);
}

export function artistPage(
  artistId: string,
  signal?: AbortSignal,
): Promise<ArtistPage> {
  return request<ArtistPage>(
    "GET",
    `/api/artists/${artistId}`,
    undefined,
    signal,
  );
}

// Says in the user's words what should change about an artist; answers with the rewritten profile. A name
// another artist already has is refused with 409.
export function changeArtist(artistId: string, text: string): Promise<Artist> {
  return request<Artist>("POST", `/api/artists/${artistId}/change`, { text });
}

// The references pinned to the start page.
export function savedSheets(signal?: AbortSignal): Promise<Sheet[]> {
  return request<Sheet[]>("GET", "/api/sheets?pinned=1", undefined, signal);
}

// Reads a reference up on the web and rewrites it from what was found. 409 where there is no web search, 422 when
// the web had nothing.
export function readUpSheet(sheetId: string): Promise<Sheet> {
  return request<Sheet>("POST", `/api/sheets/${sheetId}/readup`);
}

// What the Start offers to tap: sentences a song can begin from, written by the model.
export type IdeaSet = {
  // Counts the sets up; 0 while there is none yet.
  seq: number;
  ideas: string[];
  // A newer set is being written: show these and ask for the ones after seq.
  refreshing: boolean;
};

// Without after: the newest set at once. With it: the answer waits until there is a set newer than that one, or
// the writing ended without one.
export function ideas(signal?: AbortSignal, after?: number): Promise<IdeaSet> {
  const path = after === undefined ? "/api/ideas" : `/api/ideas?after=${after}`;
  return request<IdeaSet>("GET", path, undefined, signal);
}

export function saveSheet(sheetId: string, saved: boolean): Promise<void> {
  return request<void>("POST", `/api/sheets/${sheetId}/save`, { saved });
}

// The picture never changes, so the browser may keep it for good.
export function coverImageUrl(coverId: string): string {
  return `/api/covers/${coverId}/image`;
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
