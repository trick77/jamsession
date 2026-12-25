import { useId } from "react";
import { coverImageUrl } from "./api";
import { hash, hueOf } from "./hue";

const MOONS = [78, 150, 214];
const SHAPES = ["rails", "train", "lake"] as const;

// Breaks a title into lines of about ten letters, as lettering.
export function lettering(title: string): string[] {
  const lines: string[] = [];
  for (const word of title.toUpperCase().split(/\s+/).filter(Boolean)) {
    const last = lines.length - 1;
    if (last >= 0 && `${lines[last]} ${word}`.length <= 10) {
      lines[last] += ` ${word}`;
    } else {
      lines.push(word);
    }
  }
  return lines;
}

// A song's picture: its cover once it has one, the placeholder until then.
export function CoverArt(props: {
  // The song's id: what the placeholder is drawn from.
  seed: string;
  title: string;
  coverId: string;
}) {
  if (!props.coverId) return <Cover seed={props.seed} title={props.title} />;
  return (
    <img
      className="art"
      src={coverImageUrl(props.coverId)}
      alt={props.title}
      loading="lazy"
    />
  );
}

// The placeholder for a cover that is not painted yet: a night landscape in the hue of its seed, with the title as
// lettering. The same seed draws the same picture.
export function Cover({ seed, title }: { seed: string; title: string }) {
  const gradient = useId();
  const h = hueOf(seed);
  const bits = hash(seed);
  const moon = MOONS[(bits >>> 9) % MOONS.length];
  const shape = SHAPES[(bits >>> 13) % SHAPES.length];
  const sky = `hsl(${h} 48% 22%)`;
  const glow = `hsl(${(h + 150) % 360} 80% 60%)`;
  const far = `hsl(${h} 48% 13%)`;
  const near = `hsl(${h} 53% 6%)`;
  const lines = lettering(title);
  const longest = Math.max(1, ...lines.map((l) => l.length));
  const size = Math.min(
    40,
    Math.round(258 / (longest * 0.84)),
    Math.round(96 / (lines.length || 1)),
  );
  return (
    <svg viewBox="0 0 300 300" role="img" aria-label={title} width="100%">
      <defs>
        <linearGradient id={gradient} x1="0" y1="0" x2="0" y2="1">
          <stop offset="0" stopColor={sky} />
          <stop offset="1" stopColor={glow} stopOpacity=".55" />
        </linearGradient>
      </defs>
      <rect width="300" height="300" fill={far} />
      <rect width="300" height="190" fill={`url(#${gradient})`} />
      <circle cx={moon} cy="72" r="30" fill={glow} />
      <path
        d="M0 176 L48 118 L92 160 L140 96 L196 158 L238 122 L300 172 V300 H0Z"
        fill={far}
      />
      <path
        d="M0 300 V214 L70 180 L150 176 L230 184 L300 210 V300Z"
        fill={near}
      />
      {shape === "rails" && (
        <g stroke={glow} strokeWidth="2.5" opacity=".55">
          <path d="M150 176 L40 300" />
          <path d="M150 176 L260 300" />
        </g>
      )}
      {shape === "train" && (
        <>
          <rect x="-10" y="184" width="320" height="30" fill={far} />
          <g fill={glow} opacity=".85">
            {[14, 62, 110, 158, 206, 254].map((x) => (
              <rect key={x} x={x} y="191" width="34" height="13" rx="3" />
            ))}
          </g>
        </>
      )}
      {shape === "lake" && (
        <g stroke={glow} strokeWidth="3" strokeLinecap="round" opacity=".5">
          <path
            d={`M${moon - 34} 196h68M${moon - 22} 208h44M${moon - 12} 220h24`}
          />
        </g>
      )}
      {lines.map((line, i) => (
        <text
          key={i}
          x="20"
          y={282 - (lines.length - 1 - i) * size * 1.04}
          fill="#fff"
          fontFamily="Futura, 'Avenir Next', sans-serif"
          fontWeight="700"
          fontSize={size}
          letterSpacing="1"
        >
          {line}
        </text>
      ))}
    </svg>
  );
}
