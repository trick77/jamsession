import type { CSSProperties } from "react";
import type { Song } from "./api";
import { copy } from "./copy";
import { CoverArt } from "./Cover";
import { tileHue } from "./hue";
import { artistPath, Link, songPath } from "./route";

const day = new Intl.DateTimeFormat("en-GB", {
  day: "numeric",
  month: "short",
});

function byRecency(songs: Song[]): Song[] {
  return [...songs].sort((a, b) => b.updatedAt.localeCompare(a.updatedAt));
}

export type Group = { artist: string; artistId: string; songs: Song[] };

// Songs by artist, the most recently touched first, both the artists and the songs of each. Songs without an
// artist come last.
export function groupByArtist(songs: Song[]): Group[] {
  const groups = new Map<string, Group>();
  for (const song of byRecency(songs)) {
    const group = groups.get(song.artist);
    if (group) group.songs.push(song);
    else {
      groups.set(song.artist, {
        artist: song.artist,
        artistId: song.artist ? song.artistId : "",
        songs: [song],
      });
    }
  }
  const named = [...groups.values()].filter((g) => g.artist);
  const nobody = groups.get("");
  return nobody ? [...named, nobody] : named;
}

export type AlbumGroup = { id: string; title: string; songs: Song[] };
export type Shelf = { loose: Song[]; albums: AlbumGroup[] };

// One artist's songs: those on no album, the most recently touched first, then the albums with their songs
// in track order (a song without a place comes after those that have one). Albums stand in the given order;
// one it does not name follows, the most recently touched first.
export function shelve(songs: Song[], order: string[] = []): Shelf {
  const loose: Song[] = [];
  const albums = new Map<string, AlbumGroup>();
  for (const song of byRecency(songs)) {
    if (!song.albumId) {
      loose.push(song);
      continue;
    }
    const album = albums.get(song.albumId);
    if (album) album.songs.push(song);
    else {
      albums.set(song.albumId, {
        id: song.albumId,
        title: song.album,
        songs: [song],
      });
    }
  }
  const place = (song: Song) =>
    song.track > 0 ? song.track : Number.MAX_SAFE_INTEGER;
  const rank = (album: AlbumGroup) => {
    const at = order.indexOf(album.id);
    return at < 0 ? order.length : at;
  };
  for (const album of albums.values()) {
    album.songs.sort((a, b) => place(a) - place(b));
  }
  return {
    loose,
    albums: [...albums.values()].sort((a, b) => rank(a) - rank(b)),
  };
}

// An artist's songs as tiles: the loose ones first, then album by album under its title.
export function Shelves(props: { songs: Song[]; order?: string[] }) {
  const { loose, albums } = shelve(props.songs, props.order);
  return (
    <>
      {loose.length > 0 && (
        <div className="tiles">
          {loose.map((song) => (
            <Tile key={song.id} song={song} />
          ))}
        </div>
      )}
      {albums.map((album) => (
        <div
          key={album.id}
          className="album"
          role="group"
          aria-label={album.title}
        >
          <h3>{album.title}</h3>
          <div className="tiles">
            {album.songs.map((song) => (
              <Tile key={song.id} song={song} />
            ))}
          </div>
        </div>
      ))}
    </>
  );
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
          <h2>
            {group.artistId ? (
              <Link to={artistPath(group.artistId)}>{group.artist}</Link>
            ) : (
              group.artist || copy.start.noArtist
            )}
          </h2>
          <Shelves songs={group.songs} />
        </section>
      ))}
    </div>
  );
}

function Tile({ song }: { song: Song }) {
  return (
    <Link
      className="tile hue"
      style={{ "--hue": tileHue(song) } as CSSProperties}
      to={songPath(song.id)}
    >
      <CoverArt seed={song.id} title={song.title} coverId={song.coverId} />
      <span>
        <b>{song.title || copy.untitled}</b>
        {day.format(new Date(song.updatedAt))}
      </span>
    </Link>
  );
}
