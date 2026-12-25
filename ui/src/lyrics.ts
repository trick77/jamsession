import { copy } from "./copy";

export type Line = {
  text: string;
  // Over all sung lines, from 1; section tags are not counted.
  n: number;
  // Within its section, from 1.
  inSection: number;
};

export type Section = {
  // As written between the brackets, without the arrangement note; empty for lines before the first tag.
  tag: string;
  // The tag in the interface's words.
  name: string;
  // What follows the dash in the tag ("soft piano"); for "Details" only.
  note: string;
  lines: Line[];
};

const TAG = /^\[(.+)\]$/;
// A dash with spaces around it, or an en/em dash, or a colon: "Verse 1 - soft piano". "Pre-Chorus" stays whole.
const NOTE = /\s+-\s+|\s*[–—]\s*|:\s*/;

// "Verse 1" → "Strophe 1"; a tag that is not a standard one stays as written.
export function sectionName(tag: string): string {
  const m = /^(.*?)\s*(\d+)?$/.exec(tag.trim());
  if (!m) return tag;
  const known = copy.sections[m[1].toLowerCase()];
  if (!known) return tag.trim();
  return m[2] ? `${known} ${m[2]}` : known;
}

// What stands between a tag's brackets, as its heading and its arrangement note.
function splitTag(inner: string): { tag: string; note: string } {
  const at = NOTE.exec(inner);
  return {
    tag: (at ? inner.slice(0, at.index) : inner).trim(),
    note: at ? inner.slice(at.index + at[0].length).trim() : "",
  };
}

// A heading as a take's line carries it ("Verse 1", with or without a note), in the interface's words.
export function sectionLabel(section: string): string {
  return sectionName(splitTag(section).tag);
}

export function parseLyrics(body: string): Section[] {
  const sections: Section[] = [];
  let n = 0;
  for (const raw of body.split("\n")) {
    const text = raw.trim();
    if (!text) continue;
    const tagged = TAG.exec(text);
    if (tagged) {
      const { tag, note } = splitTag(tagged[1]);
      sections.push({ tag, name: sectionName(tag), note, lines: [] });
      continue;
    }
    if (sections.length === 0) {
      sections.push({ tag: "", name: "", note: "", lines: [] });
    }
    const section = sections[sections.length - 1];
    section.lines.push({ text, n: ++n, inSection: section.lines.length + 1 });
  }
  return sections;
}

export function countLines(sections: Section[]): number {
  return sections.reduce((sum, s) => sum + s.lines.length, 0);
}

// What the composer shows for a tapped line.
export function lineLabel(section: Section, line: Line): string {
  return section.name
    ? copy.lyrics.lineIn(section.name, line.inSection)
    : copy.lyrics.line(line.n);
}

// The numbers (Line.n) of the lines of current that the previous version did not have at that place: what a
// longest common subsequence of the sung lines leaves over.
export function changedLines(previous: string, current: string): Set<number> {
  const sung = (body: string) =>
    parseLyrics(body).flatMap((s) => s.lines.map((l) => l.text));
  const a = sung(previous);
  const b = sung(current);
  // lcs[i][j]: the longest common subsequence of a[i..] and b[j..].
  const lcs = Array.from({ length: a.length + 1 }, () =>
    new Array<number>(b.length + 1).fill(0),
  );
  for (let i = a.length - 1; i >= 0; i--) {
    for (let j = b.length - 1; j >= 0; j--) {
      lcs[i][j] =
        a[i] === b[j]
          ? lcs[i + 1][j + 1] + 1
          : Math.max(lcs[i + 1][j], lcs[i][j + 1]);
    }
  }
  const changed = new Set<number>();
  let i = 0;
  let j = 0;
  while (j < b.length) {
    if (i < a.length && a[i] === b[j]) {
      i++;
      j++;
    } else if (i < a.length && lcs[i + 1][j] >= lcs[i][j + 1]) {
      i++;
    } else {
      changed.add(++j);
    }
  }
  return changed;
}
