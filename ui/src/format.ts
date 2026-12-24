import { copy } from "./copy";

// 72 → "1:12".
export function clock(seconds: number): string {
  const s = Math.max(0, Math.round(seconds));
  return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, "0")}`;
}

// "A minor" → "a-Moll", "Bb major" → "B-Dur", as a musician here would write it. Anything else stays as it came.
export function keyName(keyscale: string): string {
  const m = /^([A-Ga-g])\s*([#♯b♭]?)\s*(major|minor|maj|min|m)?$/i.exec(
    keyscale.trim(),
  );
  if (!m) return keyscale.trim();
  const letter = m[1].toUpperCase();
  const sharp = m[2] === "#" || m[2] === "♯";
  const flat = m[2] === "b" || m[2] === "♭";
  let note = letter === "B" ? "H" : letter;
  if (sharp) note += "is";
  if (flat) {
    if (letter === "B") note = "B";
    else if (letter === "E" || letter === "A") note = `${letter}s`;
    else note = `${letter}es`;
  }
  const minor = /^m(in(or)?)?$/i.test(m[3] ?? "");
  return minor ? copy.key.minor(note.toLowerCase()) : copy.key.major(note);
}

export type Facts = {
  bpm?: number;
  keyscale?: string;
  beats?: number;
  seconds?: number;
};

// "84 BPM, a-Moll, 4/4, 3:00"; a value the model decides itself (0 or empty) is left out. For "Details" only.
export function facts(f: Facts): string {
  const parts: string[] = [];
  if (f.bpm) parts.push(copy.details.tempo(f.bpm));
  if (f.keyscale) parts.push(keyName(f.keyscale));
  if (f.beats) parts.push(`${f.beats}/4`);
  if (f.seconds) parts.push(clock(f.seconds));
  return parts.join(", ");
}
