import type { CSSProperties } from "react";
import type { Song } from "./api";
import { copy } from "./copy";
import { Cover } from "./Cover";
import { hueOf } from "./hue";
import { Link, songPath } from "./route";

const day = new Intl.DateTimeFormat("de-CH", {
  day: "numeric",
  month: "short",
});

export type Group = { artist: string; songs: Song[] };

// Songs by artist, the most recently touched first, both the artists and the songs of each.
export function groupByArtist(songs: Song[]): Group[] {
  const groups = new Map<string, Song[]>();
  const byRecency = [...songs].sort((a, b) =>
    b.updatedAt.localeCompare(a.updatedAt),
  );
  for (const song of byRecency) {
    const group = groups.get(song.artist);
    if (group) group.push(song);
    else groups.set(song.artist, [song]);
  }
  return [...groups].map(([artist, songs]) => ({ artist, songs }));
}

export function Library({ songs }: { songs: Song[] }) {
  return (
    <div>
      {groupByArtist(songs).map((group) => (
        <section
          key={group.artist}
          className="artist"
          aria-label={group.artist || copy.start.noArtist}
        >
          <h2>{group.artist || copy.start.noArtist}</h2>
          <div className="tiles">
            {group.songs.map((song) => (
              <Tile key={song.id} song={song} />
            ))}
          </div>
        </section>
      ))}
    </div>
  );
}

function Tile({ song }: { song: Song }) {
  return (
    <Link
      className="tile hue"
      style={{ "--hue": hueOf(song.id) } as CSSProperties}
      to={songPath(song.id)}
    >
      <Cover seed={song.id} title={song.title} />
      <span>
        <b>{song.title || copy.untitled}</b>
        {day.format(new Date(song.updatedAt))}
      </span>
    </Link>
  );
}
