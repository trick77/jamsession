import { useEffect, useState } from "react";
import {
  ApiError,
  artistPage,
  changeArtist,
  type Artist,
  type ArtistPage as Page,
} from "../api";
import { copy } from "../copy";
import { artistHue } from "../hue";
import { Shelves } from "../Library";
import { PlayerBar } from "../player";
import { Link, startPath } from "../route";
import { Composer } from "../song/Composer";
import { useHue } from "../useHue";

const PARTS = [
  ["sound", copy.artist.sound, copy.artist.noSound],
  ["look", copy.artist.look, copy.artist.noLook],
  ["voice", copy.artist.voice, copy.artist.noVoice],
  ["proven", copy.artist.proven, copy.artist.noProven],
] as const;

type Part = (typeof PARTS)[number][0];

type Loaded =
  { kind: "loading" } | { kind: "failed" } | { kind: "ready"; page: Page };

// What a request to change the profile came to: being answered, refused because the name is taken, or lost.
type Change =
  | { kind: "idle" }
  | { kind: "busy" }
  | { kind: "taken" }
  | { kind: "failed"; text: string };

// An artist: who they are as four readable texts, their songs, and one field to say what should change.
export function ArtistPage({ artistId }: { artistId: string }) {
  const [state, setState] = useState<Loaded>({ kind: "loading" });
  const [attempt, setAttempt] = useState(0);
  const [change, setChange] = useState<Change>({ kind: "idle" });
  // The parts the last change rewrote, so the reader sees what it did.
  const [rewritten, setRewritten] = useState<Part[]>([]);

  useEffect(() => {
    const abort = new AbortController();
    artistPage(artistId, abort.signal).then(
      (page) => setState({ kind: "ready", page }),
      (err: unknown) => {
        if (abort.signal.aborted) return;
        console.error(err);
        setState({ kind: "failed" });
      },
    );
    return () => abort.abort();
  }, [artistId, attempt]);

  const page = state.kind === "ready" ? state.page : null;
  const artist = page?.artist;
  useHue(artist ? artistHue(artist) : undefined);

  const say = (text: string, before: Artist) => {
    setChange({ kind: "busy" });
    changeArtist(artistId, text).then(
      (after) => {
        setRewritten(
          PARTS.map(([part]) => part).filter((p) => after[p] !== before[p]),
        );
        setState((had) =>
          had.kind === "ready"
            ? { kind: "ready", page: { ...had.page, artist: after } }
            : had,
        );
        setChange({ kind: "idle" });
      },
      (err: unknown) => {
        console.error(err);
        setChange(
          err instanceof ApiError && err.status === 409
            ? { kind: "taken" }
            : { kind: "failed", text },
        );
      },
    );
  };

  return (
    <>
      <div className="top">
        <header className="bar">
          <Link className="mark" to="/">
            {copy.wordmark}
          </Link>
          {artist && (
            <Link className="ghost" to={startPath(artist.name)}>
              {copy.newSong}
            </Link>
          )}
        </header>
      </div>
      <main className="place" aria-label={copy.artist.place}>
        {state.kind === "loading" && (
          <p className="quiet" role="status">
            {copy.artist.loading}
          </p>
        )}
        {state.kind === "failed" && (
          <p className="quiet" role="status">
            {copy.artist.loadFailed}
            <button
              type="button"
              className="ghost"
              onClick={() => {
                setState({ kind: "loading" });
                setAttempt((n) => n + 1);
              }}
            >
              {copy.retry}
            </button>
            <Link className="ghost" to="/">
              {copy.song.back}
            </Link>
          </p>
        )}
        {page && artist && (
          <>
            <div>
              <p className="kicker">{copy.artist.place}</p>
              <h1 className="k-name">{artist.name}</h1>
            </div>
            <section className="profile" aria-label={copy.artist.profile}>
              {PARTS.map(([part, label, invitation]) => (
                <div
                  key={part}
                  className={rewritten.includes(part) ? "chg" : undefined}
                >
                  <h2 className="tag">{label}</h2>
                  {artist[part] ? (
                    <p>{artist[part]}</p>
                  ) : (
                    <p className="invite">{invitation}</p>
                  )}
                </div>
              ))}
            </section>
            <section className="shelf" aria-label={copy.artist.songs}>
              <h2 className="kicker">{copy.artist.songs}</h2>
              {page.songs.length === 0 ? (
                <p className="quiet">{copy.artist.noSongs}</p>
              ) : (
                <Shelves
                  songs={page.songs}
                  order={page.albums.map((a) => a.id)}
                />
              )}
            </section>
          </>
        )}
      </main>
      <div className="dock">
        <div className="dock-in">
          <PlayerBar />
          {change.kind === "busy" && (
            <div className="quiet" role="status">
              <span className="typing" aria-hidden="true">
                <i />
                <i />
                <i />
              </span>
              {copy.artist.changing}
            </div>
          )}
          {change.kind === "taken" && (
            <p className="quiet" role="status">
              {copy.artist.nameTaken}
            </p>
          )}
          {change.kind === "failed" && artist && (
            <p className="quiet" role="status">
              {copy.artist.changeFailed}
              <button
                type="button"
                className="ghost"
                onClick={() => say(change.text, artist)}
              >
                {copy.retry}
              </button>
            </p>
          )}
          {artist && (
            <Composer
              marks={[]}
              suggestions={[]}
              busy={change.kind === "busy"}
              onUnmark={() => {}}
              onSend={(text) => say(text, artist)}
            />
          )}
        </div>
      </div>
    </>
  );
}
