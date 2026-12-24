import { expect, test } from "vitest";
import { lettering } from "./Cover";
import { heights } from "./cards/Wave";
import { clock, facts, keyName } from "./format";
import { hash, hueOf, pageHue } from "./hue";
import { artistsOf } from "./Start";
import { groupByArtist } from "./Library";
import {
  changedLines,
  countLines,
  lineLabel,
  parseLyrics,
  sectionName,
} from "./lyrics";
import {
  fixOf,
  marksOf,
  namesOf,
  planOf,
  staleness,
  suggestionsOf,
  versionOf,
} from "./model";
import { parseRoute, songPath } from "./route";
import { BODY_1, BODY_2, item, recording, song, take } from "./test/fixtures";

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

test("a page takes the artist's hue, without an artist the song's", () => {
  expect(pageHue({ id: "s1", artist: "Nachtzug" })).toBe(hueOf("Nachtzug"));
  expect(pageHue({ id: "s2", artist: "Nachtzug" })).toBe(hueOf("Nachtzug"));
  expect(pageHue({ id: "s1", artist: "" })).toBe(hueOf("s1"));
});

test("lyrics split into sections at tags, with lines counted over the song", () => {
  const sections = parseLyrics(BODY_1);
  expect(sections.map((s) => s.name)).toEqual([
    "Strophe 1",
    "Refrain",
    "Strophe 2",
  ]);
  expect(sections[0].tag).toBe("Verse 1");
  expect(sections[0].note).toBe("soft guitar");
  expect(sections[1].note).toBe("");
  expect(sections[2].lines.map((l) => [l.n, l.inSection])).toEqual([
    [5, 1],
    [6, 2],
    [7, 3],
  ]);
  expect(countLines(sections)).toBe(7);
  expect(lineLabel(sections[2], sections[2].lines[2])).toBe(
    "Strophe 2, Zeile 3",
  );
});

test("lines before the first tag form a section without a name", () => {
  const sections = parseLyrics("Erste Zeile\n\n  Zweite Zeile  \n[Outro]\n");
  expect(sections).toHaveLength(2);
  expect(sections[0].name).toBe("");
  expect(sections[0].lines.map((l) => l.text)).toEqual([
    "Erste Zeile",
    "Zweite Zeile",
  ]);
  expect(lineLabel(sections[0], sections[0].lines[1])).toBe("Zeile 2");
  expect(sections[1]).toMatchObject({ name: "Outro", lines: [] });
  expect(parseLyrics("")).toEqual([]);
});

test("standard tags read in German, others stay as written", () => {
  expect(sectionName("Verse 2")).toBe("Strophe 2");
  expect(sectionName("chorus")).toBe("Refrain");
  expect(sectionName("Pre-Chorus")).toBe("Vor-Refrain");
  expect(sectionName("Bridge")).toBe("Bridge");
  expect(sectionName("Intro")).toBe("Intro");
  expect(sectionName("Outro")).toBe("Outro");
  expect(sectionName("Jodel 2")).toBe("Jodel 2");
});

test("the arrangement note follows a dash, an en dash or a colon", () => {
  const [a, b, c, d] = parseLyrics(
    "[Chorus - full band]\n[Verse 1 – leise]\n[Bridge: nur Stimme]\n[Pre-Chorus]",
  );
  expect([a.name, a.note]).toEqual(["Refrain", "full band"]);
  expect([b.name, b.note]).toEqual(["Strophe 1", "leise"]);
  expect([c.name, c.note]).toEqual(["Bridge", "nur Stimme"]);
  expect([d.name, d.note]).toEqual(["Vor-Refrain", ""]);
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

test("keys read the way a musician here writes them", () => {
  expect(keyName("A minor")).toBe("a-Moll");
  expect(keyName("C major")).toBe("C-Dur");
  expect(keyName("F# minor")).toBe("fis-Moll");
  expect(keyName("Bb major")).toBe("B-Dur");
  expect(keyName("B minor")).toBe("h-Moll");
  expect(keyName("Eb major")).toBe("Es-Dur");
  expect(keyName("Db")).toBe("Des-Dur");
  expect(keyName("Am")).toBe("a-Moll");
  expect(keyName("dorisch auf D")).toBe("dorisch auf D");
});

test("the values under Details leave out what the model decides itself", () => {
  expect(facts({ bpm: 84, keyscale: "A minor", beats: 4, seconds: 180 })).toBe(
    "84 BPM, a-Moll, 4/4, 3:00",
  );
  expect(facts({ bpm: 0, keyscale: "", beats: 3, seconds: 0 })).toBe("3/4");
  expect(facts({})).toBe("");
});

test("an item's data is read leniently", () => {
  const mark = { kind: "line", ref: "l1", line: 3, label: "Zeile 3" };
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
  expect(fixOf(item("note", { data: { fix: "Nochmal" } }))).toBe("Nochmal");
  expect(fixOf(item("note"))).toBe("");
  expect(planOf(take("t", { plan: "" }))).toEqual({});
  expect(planOf(take("t"))).toEqual({ bpm: 84, keyscale: "A minor", beats: 4 });
});

test("a recording is stale when the text or the style it was made from no longer counts", () => {
  expect(staleness(song(), recording())).toBeNull();
  expect(staleness(song({ lyricsId: "l2" }), recording())).toBe("lyrics");
  expect(staleness(song({ styleId: "st2" }), recording())).toBe("style");
  expect(
    staleness(song({ lyricsId: "", styleId: "" }), recording()),
  ).toBeNull();
  expect(versionOf([{ id: "a" }, { id: "b" }], "b")).toBe(2);
  expect(versionOf([{ id: "a" }], "")).toBe(0);
});

test("the address names the place", () => {
  expect(parseRoute("/")).toEqual({ place: "start" });
  expect(parseRoute("/songs/abc")).toEqual({ place: "song", id: "abc" });
  expect(parseRoute("/songs/a%20b/")).toEqual({ place: "song", id: "a b" });
  expect(parseRoute("/songs/")).toEqual({ place: "start" });
  expect(parseRoute("/anything/else")).toEqual({ place: "start" });
  expect(songPath("a b")).toBe("/songs/a%20b");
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
