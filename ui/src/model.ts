import type {
  Cover,
  Item,
  Line,
  Mark,
  Recording,
  Take,
  Thread,
  Tune,
} from "./api";
import type { Facts } from "./format";

function parse(text: string): Record<string, unknown> {
  if (!text) return {};
  try {
    const value: unknown = JSON.parse(text);
    return typeof value === "object" && value !== null
      ? (value as Record<string, unknown>)
      : {};
  } catch {
    return {};
  }
}

function strings(value: unknown): string[] {
  return Array.isArray(value)
    ? value.filter((v): v is string => typeof v === "string")
    : [];
}

// The markers a "user" item was sent with, or the ones a "note" item's fix is sent with.
export function marksOf(item: Item): Mark[] {
  const marks = parse(item.data).marks;
  if (!Array.isArray(marks)) return [];
  return marks.filter(
    (m): m is Mark =>
      typeof m === "object" && m !== null && typeof m.label === "string",
  );
}

// At most three next things to say, from an "assistant" item.
export function suggestionsOf(item: Item): string[] {
  return strings(parse(item.data).suggestions).slice(0, 3);
}

export function namesOf(item: Item): {
  what: "title" | "artist" | "album";
  names: string[];
} {
  const data = parse(item.data);
  return {
    what: data.what === "artist" || data.what === "album" ? data.what : "title",
    names: strings(data.names),
  };
}

// The message that accepts a "note" item's proposed fix; empty when it proposes none.
export function fixOf(item: Item): string {
  const fix = parse(item.data).fix;
  return typeof fix === "string" ? fix : "";
}

// What the music model planned for a take; empty until known.
export function planOf(take: Take): Facts {
  const plan = parse(take.plan);
  return {
    bpm: typeof plan.bpm === "number" ? plan.bpm : undefined,
    keyscale: typeof plan.keyscale === "string" ? plan.keyscale : undefined,
    beats: typeof plan.beats === "number" ? plan.beats : undefined,
  };
}

// The take a recording's card shows first: the one the server gave a reason, the first of them when there are
// several, else the first. The server marks its pick this way and never reorders the takes.
export function leadTake(takes: Take[]): Take | undefined {
  return takes.find((t) => t.reason !== "") ?? takes[0];
}

// A take whose lines are still being listened for.
export function isListening(take: Take): boolean {
  return take.align === "queued" || take.align === "running";
}

// A line the take sings at a known place.
export function isTimed(line: Line): boolean {
  return line.state !== "unsung" && line.end > 0;
}

// How long a line stays the current one after its end while nothing else is sung: a breath between two lines
// does not blank it, an instrumental part does.
export const LINGER_SECONDS = 4;

// The line being sung at the given second of a take, or the one just sung; null before the first, in a longer
// gap and after the last. Of two lines sung at once the lead counts, not the backing; of two that began
// together, the later in the text.
export function lineAt(lines: Line[], time: number): Line | null {
  let sung: Line | null = null;
  let last: Line | null = null;
  for (const line of lines) {
    if (!isTimed(line) || line.start > time) continue;
    if (time < line.end) {
      if (
        !sung ||
        (sung.backing && !line.backing) ||
        (sung.backing === line.backing && line.start >= sung.start)
      ) {
        sung = line;
      }
    } else if (
      !last ||
      line.end > last.end ||
      (line.end === last.end && (last.backing || !line.backing))
    ) {
      last = line;
    }
  }
  if (sung) return sung;
  return last && time - last.end < LINGER_SECONDS ? last : null;
}

export function isActive(recording: Recording): boolean {
  return recording.status === "queued" || recording.status === "running";
}

// How a recording differs from what counts now; each has its words in copy.take.stale. "noTune": it was made without
// the song's tune; "tuneOff": it follows one and the song none; "higher" and "lower": it sings the tune that way
// against where it is set now.
export type Staleness =
  "lyrics" | "style" | "noTune" | "otherTune" | "tuneOff" | "higher" | "lower";

export function staleness(
  { song, tunes }: Pick<Thread, "song" | "tunes">,
  recording: Recording,
): Staleness | null {
  if (song.lyricsId && recording.lyricsId !== song.lyricsId) return "lyrics";
  if (song.styleId && recording.styleId !== song.styleId) return "style";
  const tune = tunes.find((t) => t.id === recording.tuneId);
  if (recording.tuneId !== song.tuneId) {
    if (!recording.tuneId) return "noTune";
    // That one is about to be the song's.
    if (tune?.status === "listening") return null;
    return song.tuneId ? "otherTune" : "tuneOff";
  }
  // A queued recording takes the octaves as they are when it starts.
  if (!tune || recording.status === "queued") return null;
  if (recording.tuneOctaves === tune.octaves) return null;
  return recording.tuneOctaves > tune.octaves ? "higher" : "lower";
}

// The tune a queued recording waits for, while that one is still being listened to.
export function awaitedTune(
  thread: Thread,
  recording: Recording,
): Tune | undefined {
  if (recording.status !== "queued" || !recording.tuneId) return undefined;
  return thread.tunes.find(
    (t) => t.id === recording.tuneId && t.status === "listening",
  );
}

// A cover that is waiting for its turn or being painted.
export function isMaking(cover: Cover): boolean {
  return cover.status === "queued" || cover.status === "running";
}

// Whether two letterings spell the same, whatever their case and spacing.
export function sameLettering(a: string, b: string): boolean {
  const plain = (text: string) => text.toLowerCase().replace(/\s+/g, "");
  return plain(a) === plain(b);
}

// What the finished picture spells instead of what it should, "" when the writing is missing altogether (an
// edit can wipe it); null when it spells it right, was never looked at, or should spell nothing.
export function misspelt(cover: Cover): string | null {
  if (!cover.lettering) return null;
  const read = cover.read.trim();
  // Nothing read is a finding only once the picture was looked at; the hue says that it was.
  if (!read) return cover.hue >= 0 ? "" : null;
  return sameLettering(cover.lettering, read) ? null : read;
}

// A page a style sheet names, as a link may show it: its host without "www.". Null for anything that is not a
// web address, which must not become a link.
export function hostOf(url: string): string | null {
  try {
    const parsed = new URL(url);
    if (parsed.protocol !== "https:" && parsed.protocol !== "http:") {
      return null;
    }
    return parsed.host.replace(/^www\./, "");
  } catch {
    return null;
  }
}

// Versions are numbered in the order they were made, from 1; 0 when the id names none.
export function versionOf(rows: { id: string }[], id: string): number {
  return rows.findIndex((r) => r.id === id) + 1;
}

// The DOM id of the card an item is shown as, for the Stand to jump to.
export function cardId(item: Item): string {
  return `card-${item.id}`;
}

export function findLast<T>(
  rows: T[],
  match: (row: T) => boolean,
): T | undefined {
  for (let i = rows.length - 1; i >= 0; i--) {
    if (match(rows[i])) return rows[i];
  }
  return undefined;
}

// The last item of a kind that shows the given row.
export function itemFor(
  thread: Thread,
  kind: Item["kind"],
  ref: string,
): Item | undefined {
  return findLast(thread.items, (i) => i.kind === kind && i.ref === ref);
}
