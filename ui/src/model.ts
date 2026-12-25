import type { Item, Mark, Recording, Song, Take, Thread } from "./api";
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
  what: "title" | "artist";
  names: string[];
} {
  const data = parse(item.data);
  return {
    what: data.what === "artist" ? "artist" : "title",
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

export function isActive(recording: Recording): boolean {
  return recording.status === "queued" || recording.status === "running";
}

// What a recording was sung from that no longer counts.
export function staleness(
  song: Song,
  recording: Recording,
): "lyrics" | "style" | null {
  if (song.lyricsId && recording.lyricsId !== song.lyricsId) return "lyrics";
  if (song.styleId && recording.styleId !== song.styleId) return "style";
  return null;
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
