import { useMemo, type MouseEvent } from "react";
import { copy } from "../copy";
import { useProgress } from "../player";

// Bar heights in percent that look like a song: quiet at both ends. The same seed draws the same bars.
export function heights(seed: number, count: number): number[] {
  let x = Math.abs(Math.trunc(seed)) % 233280;
  const out: number[] = [];
  for (let i = 0; i < count; i++) {
    x = (x * 9301 + 49297) % 233280;
    const swell = 0.55 + 0.45 * Math.sin((i / count) * Math.PI);
    out.push(18 + Math.round((x / 233280) * 82 * swell));
  }
  return out;
}

// A take as bars: what has played is coloured, a tap jumps there.
export function Wave(props: {
  takeId: string;
  seed: number;
  // 0 to 1 along the take.
  onSeek(fraction: number): void;
}) {
  const progress = useProgress(props.takeId);
  const bars = useMemo(() => heights(props.seed, 56), [props.seed]);
  const onClick = (e: MouseEvent<HTMLButtonElement>) => {
    const box = e.currentTarget.getBoundingClientRect();
    // A keyboard "click" has no place: it starts from the beginning.
    const at = box.width > 0 ? (e.clientX - box.left) / box.width : 0;
    props.onSeek(Math.min(1, Math.max(0, at)));
  };
  return (
    <button
      type="button"
      className="wave"
      aria-label={copy.take.seek}
      title={copy.take.seek}
      onClick={onClick}
    >
      {bars.map((height, i) => (
        <i
          key={i}
          style={{ height: `${height}%` }}
          className={i / bars.length < progress ? "p" : undefined}
        />
      ))}
    </button>
  );
}
