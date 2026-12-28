import type {
  Artist,
  Cover,
  Item,
  ItemKind,
  Line,
  Lyrics,
  Recording,
  Sheet,
  Song,
  Style,
  Take,
  Thread,
  Tune,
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
    albumId: "",
    album: "",
    track: 0,
    title: "Nachtzug nach Chur",
    lyricsId: "l1",
    styleId: "st1",
    takeId: "t1",
    coverId: "",
    tuneId: "",
    hue: -1,
    createdAt: "2026-12-24T20:00:00Z",
    updatedAt: "2026-12-24T21:00:00Z",
    ...over,
  };
}

export function artist(over: Partial<Artist> = {}): Artist {
  return {
    id: "a1",
    name: "Nachtzug",
    sound: "Slow, warm songs in a minor key.",
    look: "Night blue and a single warm light.",
    voice: "Tells in the first person and in simple sentences.",
    proven: "",
    hue: -1,
    createdAt: NEVER,
    updatedAt: NEVER,
    ...over,
  };
}

export function cover(over: Partial<Cover> = {}): Cover {
  return {
    id: "c1",
    songId: "s1",
    baseId: "",
    summary: "A train rides through the night.",
    prompt: "a night train crossing a viaduct, deep blue, one warm light",
    lettering: "Nachtzug nach Chur",
    read: "Nachtzug nach Chur",
    model: "painter-1",
    status: "done",
    hasImage: true,
    hue: 200,
    costNanoUsd: 0,
    createdAt: NEVER,
    ...over,
  };
}

export function tune(over: Partial<Tune> = {}): Tune {
  return {
    id: "tu1",
    songId: "s1",
    name: "Moonlight.mp3",
    status: "ready",
    hasScore: true,
    bpm: 128,
    keyscale: "A minor",
    beats: 4,
    seconds: 222,
    octaves: 0,
    createdAt: NEVER,
    ...over,
  };
}

export function sheet(over: Partial<Sheet> = {}): Sheet {
  return {
    id: "sh1",
    songId: "s1",
    kind: "artist",
    name: "Gleisarbeiter",
    summary: "Rough and slow, a deep voice over an organ.",
    traits: "slow tempo, rough baritone, sustained organ, sparse drums",
    known: true,
    sources: [
      { title: "Die Gleisarbeiter", url: "https://www.example.org/wiki/x" },
      { title: "", url: "https://musik.example.com/gleis" },
    ],
    lyrics: "",
    lyricsSource: "",
    saved: false,
    songs: 0,
    createdAt: NEVER,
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
    summary: "Rather slow, in a minor key.",
    caption: "slow folk ballad, close female vocal",
    genre: "Folk",
    bpm: 84,
    keyscale: "A minor",
    beats: 4,
    seconds: 180,
    sheetId: "",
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
    align: "",
    lines: [],
    fidelity: -1,
    extra: -1,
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
    tuneId: "",
    tuneOctaves: 0,
    status: "done",
    createdAt: NEVER,
    finishedAt: NEVER,
    sourceTakeId: "",
    keepSeconds: 0,
    takes: [
      take("t1", { reason: "sings all the lyrics" }),
      take("t2", { seconds: 188, reason: "skips a line" }),
      take("t3", { seconds: 200 }),
    ],
    ...over,
  };
}

export function line(index: number, over: Partial<Line> = {}): Line {
  return {
    index,
    text: `Zeile ${index}`,
    section: "Verse 1",
    backing: false,
    state: "sure",
    start: 0,
    end: 0,
    ...over,
  };
}

// BODY_1 as a take sings it: the chorus has a backing line behind the lead, verse 2 loses its last line.
export const LINES: Line[] = [
  line(1, { text: "Gleis sieben, kurz nach elf", start: 12, end: 16 }),
  line(2, {
    text: "Der Kaffee kalt, die Stadt wird klein",
    state: "unsure",
    start: 17,
    end: 22,
  }),
  line(5, {
    text: "Nachtzug nach Chur",
    section: "Chorus",
    start: 40,
    end: 45,
  }),
  line(6, {
    text: "(nach Chur)",
    section: "Chorus",
    backing: true,
    start: 43,
    end: 45,
  }),
  line(9, {
    text: "Ein Fremder summt ein altes Lied",
    section: "Verse 2",
    start: 70,
    end: 75,
  }),
  line(11, {
    text: "Draussen ziehen Dörfer ohne Namen",
    section: "Verse 2",
    state: "unsung",
  }),
];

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
    covers: [],
    tunes: [],
    sheets: [],
    exclusions: [],
    answering: false,
    ...over,
  };
}
