import { expect, test } from "vitest";
import type { Recording, Song } from "./api";
import { audioType } from "./audio";
import { copy } from "./copy";
import { lettering } from "./Cover";
import { heights } from "./cards/Wave";
import { clock, facts, feel, keyName } from "./format";
import { artistHue, hash, hueOf, pageHue, tileHue } from "./hue";
import { artistsOf, toggleStyle, whoList } from "./Start";
import { groupByArtist, shelve } from "./Library";
import {
  changedLines,
  countLines,
  lineLabel,
  parseLyrics,
  sectionName,
} from "./lyrics";
import {
  fixOf,
  hostOf,
  isMaking,
  marksOf,
  misspelt,
  namesOf,
  planOf,
  sameLettering,
  staleness,
  suggestionsOf,
  versionOf,
} from "./model";
import { artistPath, parseRoute, songPath, startPath } from "./route";
import {
  artist,
  BODY_1,
  BODY_2,
  cover,
  item,
  recording,
  song,
  take,
  tune,
} from "./test/fixtures";

test("a hue is a whole number from 0 to 359 and the same for the same text", () => {
  for (const text of ["", "s1", "Nachtzug", "Fräulein Föhn", "x".repeat(500)]) {
    const hue = hueOf(text);
    expect(Number.isInteger(hue)).toBe(true);
    expect(hue).toBeGreaterThanOrEqual(0);
    expect(hue).toBeLessThan(360);
    expect(hueOf(text)).toBe(hue);
  }
});

test("ids that differ in one character spread over the wheel", () => {
  const hues = new Set(
    Array.from({ length: 40 }, (_, i) => Math.floor(hueOf(`s${i}`) / 30)),
  );
  // Twelve sectors of 30 degrees: forty neighbours reach most of them.
  expect(hues.size).toBeGreaterThanOrEqual(9);
  expect(hash("s1")).not.toBe(hash("s2"));
});

test("a page takes the hue the server names; without one the artist's, without an artist the song's", () => {
  const none = { hue: -1 };
  expect(pageHue({ id: "s1", artist: "Nachtzug", ...none })).toBe(
    hueOf("Nachtzug"),
  );
  expect(pageHue({ id: "s2", artist: "Nachtzug", ...none })).toBe(
    hueOf("Nachtzug"),
  );
  expect(pageHue({ id: "s1", artist: "", ...none })).toBe(hueOf("s1"));
  expect(pageHue({ id: "s1", artist: "Nachtzug", hue: 0 })).toBe(0);
  expect(pageHue({ id: "s1", artist: "", hue: 359 })).toBe(359);
  expect(artistHue({ name: "Nachtzug", hue: 40 })).toBe(40);
  expect(artistHue({ name: "Nachtzug", hue: -1 })).toBe(hueOf("Nachtzug"));
  // A tile is coloured by its picture: the placeholder's hue until the song has a cover.
  expect(tileHue({ id: "s1", coverId: "", hue: 40 })).toBe(hueOf("s1"));
  expect(tileHue({ id: "s1", coverId: "c1", hue: 40 })).toBe(40);
  expect(tileHue({ id: "s1", coverId: "c1", hue: -1 })).toBe(hueOf("s1"));
});

test("letterings are compared whatever their case and spacing", () => {
  expect(sameLettering("Nachtzug nach Chur", "NACHTZUG\nNACH  CHUR")).toBe(
    true,
  );
  expect(sameLettering("Nachtzug nach Chur", "Nachtzug nach Chor")).toBe(false);
  expect(misspelt(cover())).toBeNull();
  expect(misspelt(cover({ read: " NACHTZUG NACH CHOR " }))).toBe(
    "NACHTZUG NACH CHOR",
  );
  // Looked at and nothing written: the writing is missing. Never looked at, or nothing to spell: nothing to say.
  expect(misspelt(cover({ read: "" }))).toBe("");
  expect(misspelt(cover({ read: "", hue: -1 }))).toBeNull();
  expect(copy.cover.misspelt("", "Salome")).toBe(
    'The lettering "Salome" is missing from the picture.',
  );
  expect(copy.cover.fixLetteringMessage("", "Salome")).toBe(
    'The lettering "Salome" is missing from the cover. Please add it.',
  );
  expect(misspelt(cover({ lettering: "", read: "Zufall" }))).toBeNull();
  expect(isMaking(cover({ status: "queued" }))).toBe(true);
  expect(isMaking(cover({ status: "running" }))).toBe(true);
  expect(isMaking(cover())).toBe(false);
});

test("only a web address becomes a link, shown by its host", () => {
  expect(hostOf("https://www.example.org/wiki/x")).toBe("example.org");
  expect(hostOf("http://musik.example.com:8080/a")).toBe(
    "musik.example.com:8080",
  );
  expect(hostOf("javascript:alert(1)")).toBeNull();
  expect(hostOf("not an address")).toBeNull();
});

test("an artist's songs: loose ones first, then albums in track order", () => {
  const songs = [
    song({ id: "a", updatedAt: "2026-12-01T00:00:00Z" }),
    song({ id: "b", albumId: "al1", album: "Eins", track: 2 }),
    song({ id: "c", albumId: "al1", album: "Eins", track: 1 }),
    song({ id: "d", albumId: "al1", album: "Eins", track: 0 }),
    song({
      id: "e",
      albumId: "al2",
      album: "Zwei",
      track: 1,
      updatedAt: "2026-12-25T00:00:00Z",
    }),
    song({ id: "f", updatedAt: "2026-12-02T00:00:00Z" }),
  ];
  const ids = (shelf: ReturnType<typeof shelve>) => [
    shelf.loose.map((s) => s.id),
    ...shelf.albums.map((a) => [a.title, ...a.songs.map((s) => s.id)]),
  ];
  // Without an order the most recently touched album leads.
  expect(ids(shelve(songs))).toEqual([
    ["f", "a"],
    ["Zwei", "e"],
    ["Eins", "c", "b", "d"],
  ]);
  expect(ids(shelve(songs, ["al1", "al2"]))).toEqual([
    ["f", "a"],
    ["Eins", "c", "b", "d"],
    ["Zwei", "e"],
  ]);
  // An album the order does not name follows those it names.
  expect(ids(shelve(songs, ["al1"]))[1][0]).toBe("Eins");
  expect(shelve([])).toEqual({ loose: [], albums: [] });
});

test("the artist picker offers the artists with songs first, then those without", () => {
  const songs = [
    song({ artist: "Föhn", updatedAt: "2026-12-01T00:00:00Z" }),
    song({ artist: "Nachtzug", updatedAt: "2026-12-03T00:00:00Z" }),
  ];
  expect(
    whoList(songs, [artist({ name: "Föhn" }), artist({ name: "Neu" })]),
  ).toEqual(["Nachtzug", "Föhn", "Neu"]);
});

test("a pinned reference goes into the sentence and out again", () => {
  expect(toggleStyle("", "Gleisarbeiter")).toBe(
    'in the style of "Gleisarbeiter"',
  );
  expect(toggleStyle("Ein Lied über Föhn ", "Gleisarbeiter")).toBe(
    'Ein Lied über Föhn in the style of "Gleisarbeiter"',
  );
  expect(
    toggleStyle(
      'Ein Lied in the style of "Gleisarbeiter" über Föhn',
      "Gleisarbeiter",
    ),
  ).toBe("Ein Lied über Föhn");
});

test("lyrics split into sections at tags, with lines counted over the song", () => {
  const sections = parseLyrics(BODY_1);
  expect(sections.map((s) => s.name)).toEqual(["Verse 1", "Chorus", "Verse 2"]);
  expect(sections[0].tag).toBe("Verse 1");
  expect(sections[0].note).toBe("soft guitar");
  expect(sections[1].note).toBe("");
  expect(sections[2].lines.map((l) => [l.n, l.inSection])).toEqual([
    [5, 1],
    [6, 2],
    [7, 3],
  ]);
  expect(countLines(sections)).toBe(7);
  expect(lineLabel(sections[2], sections[2].lines[2])).toBe("Verse 2, line 3");
});

test("lines before the first tag form a section without a name", () => {
  const sections = parseLyrics("Erste Zeile\n\n  Zweite Zeile  \n[Outro]\n");
  expect(sections).toHaveLength(2);
  expect(sections[0].name).toBe("");
  expect(sections[0].lines.map((l) => l.text)).toEqual([
    "Erste Zeile",
    "Zweite Zeile",
  ]);
  expect(lineLabel(sections[0], sections[0].lines[1])).toBe("Line 2");
  expect(sections[1]).toMatchObject({ name: "Outro", lines: [] });
  expect(parseLyrics("")).toEqual([]);
});

test("standard tags read in the interface's spelling, others stay as written", () => {
  expect(sectionName("Verse 2")).toBe("Verse 2");
  expect(sectionName("verse 2")).toBe("Verse 2");
  expect(sectionName("chorus")).toBe("Chorus");
  expect(sectionName("Pre-Chorus")).toBe("Pre-chorus");
  expect(sectionName("Bridge")).toBe("Bridge");
  expect(sectionName("Intro")).toBe("Intro");
  expect(sectionName("Outro")).toBe("Outro");
  expect(sectionName("Jodel 2")).toBe("Jodel 2");
});

test("the arrangement note follows a dash, an en dash or a colon", () => {
  const [a, b, c, d] = parseLyrics(
    "[Chorus - full band]\n[Verse 1 – leise]\n[Bridge: nur Stimme]\n[Pre-Chorus]",
  );
  expect([a.name, a.note]).toEqual(["Chorus", "full band"]);
  expect([b.name, b.note]).toEqual(["Verse 1", "leise"]);
  expect([c.name, c.note]).toEqual(["Bridge", "nur Stimme"]);
  expect([d.name, d.note]).toEqual(["Pre-chorus", ""]);
});

test("a diff names the lines the previous version did not have", () => {
  expect([...changedLines(BODY_1, BODY_2)]).toEqual([7]);
  expect([...changedLines(BODY_1, BODY_1)]).toEqual([]);
  // An added line does not mark the ones after it; a removed one marks nothing.
  expect([...changedLines("a\nb\nc", "a\nneu\nb\nc")]).toEqual([2]);
  expect([...changedLines("a\nb\nc", "a\nc")]).toEqual([]);
  expect([...changedLines("", "a\nb")]).toEqual([1, 2]);
  // Retagging a section changes no sung line.
  expect([...changedLines("[Verse]\na", "[Chorus]\na")]).toEqual([]);
});

test("seconds read as minutes and seconds", () => {
  expect(clock(0)).toBe("0:00");
  expect(clock(72)).toBe("1:12");
  expect(clock(192.4)).toBe("3:12");
  expect(clock(-3)).toBe("0:00");
});

test("keys read in one spelling, however the music model wrote them", () => {
  expect(keyName("A minor")).toBe("A minor");
  expect(keyName("a min")).toBe("A minor");
  expect(keyName("C major")).toBe("C major");
  expect(keyName("F# minor")).toBe("F♯ minor");
  expect(keyName("Bb major")).toBe("B♭ major");
  expect(keyName("B minor")).toBe("B minor");
  expect(keyName("Eb major")).toBe("E♭ major");
  expect(keyName("Db")).toBe("D♭ major");
  expect(keyName("Am")).toBe("A minor");
  expect(keyName("dorisch auf D")).toBe("dorisch auf D");
});

test("the values under Details leave out what the model decides itself", () => {
  expect(facts({ bpm: 84, keyscale: "A minor", beats: 4, seconds: 180 })).toBe(
    "84 BPM, A minor, 4/4, 3:00",
  );
  expect(facts({ bpm: 0, keyscale: "", beats: 3, seconds: 0 })).toBe("3/4");
  expect(facts({})).toBe("");
});

test("a tune's length and feel read in plain words, what is not known is left out", () => {
  expect(feel({ seconds: 222, bpm: 128, keyscale: "A minor" })).toBe(
    "3:42, rather fast, in a minor key",
  );
  expect(feel({ bpm: 84, keyscale: "Bb major" })).toBe(
    "rather slow, in a major key",
  );
  expect([50, 100, 170].map((bpm) => feel({ bpm }))).toEqual([
    "slow",
    "neither slow nor fast",
    "fast",
  ]);
  expect(feel({ seconds: 60, bpm: 0, keyscale: "D dorian" })).toBe("1:00");
  expect(feel({ seconds: 0, bpm: 0, keyscale: "" })).toBe("");
});

test("a file is audio by its type, or else by its name", () => {
  const type = (name: string, given = "") =>
    audioType(new File(["x"], name, { type: given }));
  expect(type("a.mp3", "audio/mpeg")).toBe("audio/mpeg");
  expect(type("a", "audio/x-m4a")).toBe("audio/x-m4a");
  expect(type("My Song.FLAC")).toBe("audio/flac");
  expect(type("a.wav", "application/octet-stream")).toBe("audio/wav");
  expect(type("a.mp4", "video/mp4")).toBe("audio/mp4");
  expect(type("a.webm", "video/webm")).toBe("audio/webm");
  expect(type("a.ogg", "application/ogg")).toBe("audio/ogg");
  expect(type("a.mov", "video/quicktime")).toBe("");
  expect(type("a.pdf")).toBe("");
  expect(type("folder")).toBe("");
});

test("an item's data is read leniently", () => {
  const mark = { kind: "line", ref: "l1", line: 3, label: "Line 3" };
  expect(marksOf(item("user", { data: { marks: [mark, 7, null] } }))).toEqual([
    mark,
  ]);
  expect(marksOf(item("user"))).toEqual([]);
  expect(marksOf({ ...item("user"), data: "not json" })).toEqual([]);
  expect(marksOf({ ...item("user"), data: "[1]" })).toEqual([]);
  expect(marksOf({ ...item("user"), data: '"text"' })).toEqual([]);
  expect(
    suggestionsOf(
      item("assistant", { data: { suggestions: ["a", "b", "c", "d", 5] } }),
    ),
  ).toEqual(["a", "b", "c"]);
  expect(
    suggestionsOf(item("assistant", { data: { suggestions: 1 } })),
  ).toEqual([]);
  expect(
    namesOf(item("names", { data: { what: "artist", names: ["X"] } })),
  ).toEqual({ what: "artist", names: ["X"] });
  expect(namesOf(item("names")).what).toBe("title");
  expect(fixOf(item("note", { data: { fix: "Again" } }))).toBe("Again");
  expect(fixOf(item("note"))).toBe("");
  expect(planOf(take("t", { plan: "" }))).toEqual({});
  expect(planOf(take("t"))).toEqual({ bpm: 84, keyscale: "A minor", beats: 4 });
});

test("a recording is stale when the text or the style it was made from no longer counts", () => {
  const against = (over: Partial<Song>, made = recording()) =>
    staleness({ song: song(over), tunes: [] }, made);
  expect(against({})).toBeNull();
  expect(against({ lyricsId: "l2" })).toBe("lyrics");
  expect(against({ styleId: "st2" })).toBe("style");
  expect(against({ lyricsId: "", styleId: "" })).toBeNull();
  expect(versionOf([{ id: "a" }, { id: "b" }], "b")).toBe(2);
  expect(versionOf([{ id: "a" }], "")).toBe(0);
});

test("a recording is stale when it does not follow the song's tune as that is set now", () => {
  const tunes = [
    tune({ octaves: 1 }),
    tune({ id: "tu2" }),
    tune({ id: "tu3", status: "listening" }),
  ];
  const against = (tuneId: string, made: Partial<Recording>) =>
    staleness({ song: song({ tuneId }), tunes }, recording(made));
  expect(against("tu1", { tuneId: "tu1", tuneOctaves: 1 })).toBeNull();
  expect(against("tu1", { tuneId: "" })).toBe("noTune");
  expect(against("tu1", { tuneId: "tu2" })).toBe("otherTune");
  expect(against("", { tuneId: "tu2" })).toBe("tuneOff");
  expect(against("tu1", { tuneId: "tu1", tuneOctaves: 0 })).toBe("lower");
  expect(against("tu1", { tuneId: "tu1", tuneOctaves: 2 })).toBe("higher");
  // It takes the octaves as they are when it starts.
  expect(against("tu1", { tuneId: "tu1", status: "queued" })).toBeNull();
  // One still listened to is about to be the song's.
  expect(against("", { tuneId: "tu3" })).toBeNull();
  expect(against("tu1", { tuneId: "tu3" })).toBeNull();
});

test("the address names the place", () => {
  expect(parseRoute("/")).toEqual({ place: "start" });
  expect(parseRoute("/songs/abc")).toEqual({ place: "song", id: "abc" });
  expect(parseRoute("/songs/a%20b/")).toEqual({ place: "song", id: "a b" });
  expect(parseRoute("/songs/")).toEqual({ place: "start" });
  expect(parseRoute("/anything/else")).toEqual({ place: "start" });
  expect(songPath("a b")).toBe("/songs/a%20b");
  expect(parseRoute("/artists/a1")).toEqual({ place: "artist", id: "a1" });
  expect(artistPath("a 1")).toBe("/artists/a%201");
  // The Start can be asked to choose an artist.
  expect(startPath("Fräulein Föhn")).toBe("/?artist=Fr%C3%A4ulein%20F%C3%B6hn");
  expect(parseRoute(startPath("Fräulein Föhn"))).toEqual({
    place: "start",
    artist: "Fräulein Föhn",
  });
  expect(startPath("")).toBe("/");
  expect(parseRoute("/?other=1")).toEqual({ place: "start" });
});

test("lettering breaks a title into short lines", () => {
  expect(lettering("Nachtzug nach Chur")).toEqual(["NACHTZUG", "NACH CHUR"]);
  expect(lettering("")).toEqual([]);
});

test("a wave is the same for the same seed and stays inside its box", () => {
  const bars = heights(48213, 56);
  expect(bars).toHaveLength(56);
  expect(heights(48213, 56)).toEqual(bars);
  expect(heights(48214, 56)).not.toEqual(bars);
  expect(Math.min(...bars)).toBeGreaterThanOrEqual(18);
  expect(Math.max(...bars)).toBeLessThanOrEqual(100);
  expect(heights(-7.5, 3)).toHaveLength(3);
});

test("the library groups by artist, the most recently touched first", () => {
  const songs = [
    song({ id: "a", artist: "Föhn", updatedAt: "2026-12-01T00:00:00Z" }),
    song({ id: "b", artist: "Nachtzug", updatedAt: "2026-12-03T00:00:00Z" }),
    song({ id: "c", artist: "", updatedAt: "2026-12-02T00:00:00Z" }),
    song({ id: "d", artist: "Föhn", updatedAt: "2026-12-04T00:00:00Z" }),
  ];
  expect(
    groupByArtist(songs).map((g) => [g.artist, g.songs.map((s) => s.id)]),
  ).toEqual([
    ["Föhn", ["d", "a"]],
    ["Nachtzug", ["b"]],
    ["", ["c"]],
  ]);
  expect(artistsOf(songs)).toEqual(["Föhn", "Nachtzug"]);
});
