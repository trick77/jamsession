import { copy } from "./copy";

// 72 → "1:12".
export function clock(seconds: number): string {
  const s = Math.max(0, Math.round(seconds));
  return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, "0")}`;
}

// "a min" → "A minor", "Bb major" → "B♭ major": one spelling, however the music model wrote it. Anything else
// stays as it came.
export function keyName(keyscale: string): string {
  const key = parseKey(keyscale);
  if (!key) return keyscale.trim();
  return key.minor ? copy.key.minor(key.note) : copy.key.major(key.note);
}

function parseKey(keyscale: string): { note: string; minor: boolean } | null {
  const m = /^([A-Ga-g])\s*([#♯b♭]?)\s*(major|minor|maj|min|m)?$/i.exec(
    keyscale.trim(),
  );
  if (!m) return null;
  let note = m[1].toUpperCase();
  if (m[2] === "#" || m[2] === "♯") note += "♯";
  if (m[2] === "b" || m[2] === "♭") note += "♭";
  return { note, minor: /^m(in(or)?)?$/i.test(m[3] ?? "") };
}

function pace(bpm: number): string {
  if (bpm < 70) return copy.tune.pace.slow;
  if (bpm < 95) return copy.tune.pace.ratherSlow;
  if (bpm < 115) return copy.tune.pace.medium;
  if (bpm < 145) return copy.tune.pace.ratherFast;
  return copy.tune.pace.fast;
}

// "3:42, rather fast, in a minor key": the same values for someone who cannot name a tempo or a key. What is not
// known is left out.
export function feel(f: Facts): string {
  const parts: string[] = [];
  if (f.seconds) parts.push(clock(f.seconds));
  if (f.bpm) parts.push(pace(f.bpm));
  const key = parseKey(f.keyscale ?? "");
  if (key) parts.push(key.minor ? copy.tune.minor : copy.tune.major);
  return parts.join(", ");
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
