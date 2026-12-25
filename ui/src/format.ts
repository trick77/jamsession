import { copy } from "./copy";

// 72 → "1:12".
export function clock(seconds: number): string {
  const s = Math.max(0, Math.round(seconds));
  return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, "0")}`;
}

// "a min" → "A minor", "Bb major" → "B♭ major": one spelling, however the music model wrote it. Anything else
// stays as it came.
export function keyName(keyscale: string): string {
  const m = /^([A-Ga-g])\s*([#♯b♭]?)\s*(major|minor|maj|min|m)?$/i.exec(
    keyscale.trim(),
  );
  if (!m) return keyscale.trim();
  let note = m[1].toUpperCase();
  if (m[2] === "#" || m[2] === "♯") note += "♯";
  if (m[2] === "b" || m[2] === "♭") note += "♭";
  const minor = /^m(in(or)?)?$/i.test(m[3] ?? "");
  return minor ? copy.key.minor(note) : copy.key.major(note);
}

export type Facts = {
  bpm?: number;
  keyscale?: string;
  beats?: number;
  seconds?: number;
};

// "84 BPM, A minor, 4/4, 3:00"; a value the model decides itself (0 or empty) is left out. For "Details" only.
export function facts(f: Facts): string {
  const parts: string[] = [];
  if (f.bpm) parts.push(copy.details.tempo(f.bpm));
  if (f.keyscale) parts.push(keyName(f.keyscale));
  if (f.beats) parts.push(`${f.beats}/4`);
  if (f.seconds) parts.push(clock(f.seconds));
  return parts.join(", ");
}
