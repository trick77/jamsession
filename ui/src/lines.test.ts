import { expect, test } from "vitest";
import { bySection } from "./cards/Lines";
import { sectionLabel } from "./lyrics";
import {
  isListening,
  isTimed,
  leadTake,
  lineAt,
  LINGER_SECONDS,
} from "./model";
import { line, LINES, take } from "./test/fixtures";

const at = (seconds: number, lines = LINES) =>
  lineAt(lines, seconds)?.text ?? null;

test("the current line: none before the first, the one being sung, none after the last", () => {
  expect(at(0)).toBeNull();
  expect(at(11.9)).toBeNull();
  expect(at(12)).toBe("Gleis sieben, kurz nach elf");
  expect(at(15.9)).toBe("Gleis sieben, kurz nach elf");
  // An unsure line is a line like any other.
  expect(at(20)).toBe("Der Kaffee kalt, die Stadt wird klein");
  expect(at(74)).toBe("Ein Fremder summt ein altes Lied");
  expect(at(75 + LINGER_SECONDS)).toBeNull();
  expect(at(500)).toBeNull();
  expect(lineAt([], 10)).toBeNull();
});

test("between two lines the one just sung stays for a breath, not through an instrumental part", () => {
  // 16 to 17: a breath.
  expect(at(16.5)).toBe("Gleis sieben, kurz nach elf");
  // 22 to 40: the line lingers, then nothing is current until the chorus.
  expect(at(22)).toBe("Der Kaffee kalt, die Stadt wird klein");
  expect(at(22 + LINGER_SECONDS - 0.1)).toBe(
    "Der Kaffee kalt, die Stadt wird klein",
  );
  expect(at(22 + LINGER_SECONDS)).toBeNull();
  expect(at(39.9)).toBeNull();
});

test("a line that is not sung is never current", () => {
  const lines = [
    line(1, { text: "a", start: 10, end: 12 }),
    line(2, { text: "gone", state: "unsung" }),
    line(3, { text: "b", start: 30, end: 32 }),
    // Called sung, but without a place: it cannot be current either.
    line(4, { text: "nowhere" }),
  ];
  expect(at(0, lines)).toBeNull();
  expect(at(1, lines)).toBeNull();
  expect(at(13, lines)).toBe("a");
  expect(at(31, lines)).toBe("b");
  expect(lines.map(isTimed)).toEqual([true, false, true, false]);
});

test("of two lines sung at once the lead counts; of two that begin together, the later in the text", () => {
  // The backing line starts inside the lead's and ends with it.
  expect(at(44)).toBe("Nachtzug nach Chur");
  expect(at(45.5)).toBe("Nachtzug nach Chur");
  const together = [
    line(1, { text: "a", start: 10, end: 14 }),
    line(2, { text: "b", start: 10, end: 14 }),
  ];
  expect(at(10, together)).toBe("b");
  expect(at(15, together)).toBe("b");
  // A backing line on its own is current like any other, and the last one heard when it ends later.
  const echo = [
    line(1, { text: "lead", start: 10, end: 12 }),
    line(2, { text: "(echo)", backing: true, start: 11, end: 14 }),
    line(3, { text: "(first)", backing: true, start: 20, end: 24 }),
    line(4, { text: "then", start: 21, end: 24 }),
  ];
  expect(at(11.5, echo)).toBe("lead");
  expect(at(13, echo)).toBe("(echo)");
  expect(at(15, echo)).toBe("(echo)");
  expect(at(22, echo)).toBe("then");
  expect(at(25, echo)).toBe("then");
  // A line with no length is the one just sung from its moment on.
  const point = [line(1, { text: "a", start: 10, end: 10 })];
  expect(at(9.9, point)).toBeNull();
  expect(at(10, point)).toBe("a");
  expect(at(10 + LINGER_SECONDS, point)).toBeNull();
});

test("the take shown first is the one the server gave a reason, else the first", () => {
  const plain = [take("t1"), take("t2"), take("t3")];
  expect(leadTake(plain)?.id).toBe("t1");
  expect(leadTake([take("t1"), take("t2", { reason: "x" })])?.id).toBe("t2");
  expect(
    leadTake([
      take("t1"),
      take("t2", { reason: "x" }),
      take("t3", { reason: "y" }),
    ])?.id,
  ).toBe("t2");
  expect(leadTake([])).toBeUndefined();
});

test("a take is being listened to while its lines wait or are looked for", () => {
  expect(
    (["", "queued", "running", "done", "failed"] as const).map((align) =>
      isListening(take("t", { align })),
    ),
  ).toEqual([false, true, true, false, false]);
});

test("lines fall into blocks under their headings, in the interface's words", () => {
  expect(
    bySection(LINES).map((g) => [g.name, g.lines.map((l) => l.index)]),
  ).toEqual([
    ["Strophe 1", [1, 2]],
    ["Refrain", [5, 6]],
    ["Strophe 2", [9, 11]],
  ]);
  // A chorus that comes back is a block of its own.
  expect(
    bySection([
      line(1, { section: "Chorus" }),
      line(3, { section: "Verse 1 - soft guitar" }),
      line(5, { section: "Chorus" }),
      line(7, { section: "" }),
    ]).map((g) => g.name),
  ).toEqual(["Refrain", "Strophe 1", "Refrain", ""]);
  expect(sectionLabel("Verse 2: leise")).toBe("Strophe 2");
  expect(sectionLabel("Jodel")).toBe("Jodel");
});
