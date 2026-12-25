import type {
  Item,
  ItemKind,
  Lyrics,
  Recording,
  Song,
  Style,
  Take,
  Thread,
} from "../api";

const NEVER = "0001-01-01T00:00:00Z";

export const BODY_1 = `[Verse 1 - soft guitar]
Gleis sieben, kurz nach elf
Der Kaffee kalt, die Stadt wird klein

[Chorus]
Nachtzug nach Chur
Nimm mich mit, so weit du fährst

[Verse 2]
Ein Fremder summt ein altes Lied
Der Schaffner nickt und geht vorbei
Draussen ziehen Dörfer ohne Namen`;

export const BODY_2 = BODY_1.replace(
  "Draussen ziehen Dörfer ohne Namen",
  "Draussen liegt der See, schwarz und still",
);

export function song(over: Partial<Song> = {}): Song {
  return {
    id: "s1",
    artistId: "a1",
    artist: "Nachtzug",
    title: "Nachtzug nach Chur",
    lyricsId: "l1",
    styleId: "st1",
    takeId: "t1",
    createdAt: "2026-12-24T20:00:00Z",
    updatedAt: "2026-12-24T21:00:00Z",
    ...over,
  };
}

export function lyrics(id: string, body: string, baseId = ""): Lyrics {
  return { id, songId: "s1", baseId, body, language: "de", createdAt: NEVER };
}

export function style(over: Partial<Style> = {}): Style {
  return {
    id: "st1",
    songId: "s1",
    summary: "Eher langsam, in Moll.",
    caption: "slow folk ballad, close female vocal",
    bpm: 84,
    keyscale: "A minor",
    beats: 4,
    seconds: 180,
    createdAt: NEVER,
    ...over,
  };
}

export function take(id: string, over: Partial<Take> = {}): Take {
  return {
    id,
    recordingId: "r1",
    songId: "s1",
    seed: 48213,
    status: "done",
    stage: "",
    fraction: 1,
    plan: JSON.stringify({ bpm: 84, keyscale: "A minor", beats: 4 }),
    seconds: 192,
    rating: 0,
    reason: "",
    hasAudio: true,
    createdAt: NEVER,
    ...over,
  };
}

export function recording(over: Partial<Recording> = {}): Recording {
  return {
    id: "r1",
    songId: "s1",
    lyricsId: "l1",
    styleId: "st1",
    status: "done",
    createdAt: NEVER,
    finishedAt: NEVER,
    takes: [
      take("t1", { reason: "singt den ganzen Text" }),
      take("t2", { seconds: 188, reason: "lässt eine Zeile aus" }),
      take("t3", { seconds: 200 }),
    ],
    ...over,
  };
}

let seq = 0;

export function item(
  kind: ItemKind,
  over: Partial<Omit<Item, "data">> & { data?: unknown } = {},
): Item {
  seq += 1;
  const { data, ...rest } = over;
  return {
    id: `i${seq}`,
    songId: "s1",
    seq,
    kind,
    text: "",
    ref: "",
    data: data === undefined ? "" : JSON.stringify(data),
    createdAt: NEVER,
    ...rest,
  };
}

export function thread(over: Partial<Thread> = {}): Thread {
  return {
    song: song(),
    items: [],
    lyrics: [lyrics("l1", BODY_1), lyrics("l2", BODY_2, "l1")],
    styles: [style()],
    recordings: [recording()],
    exclusions: [],
    answering: false,
    ...over,
  };
}
