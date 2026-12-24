import { useCallback, useEffect, useState } from "react";
import { listSongs, type Song } from "./api";

type State =
  | { kind: "loading" }
  | { kind: "failed"; message: string }
  | { kind: "ready"; songs: Song[] };

const day = new Intl.DateTimeFormat(undefined, { dateStyle: "medium" });

export default function App() {
  const [state, setState] = useState<State>({ kind: "loading" });
  // Bumped by Try again: the effect below runs anew.
  const [attempt, setAttempt] = useState(0);

  useEffect(() => {
    const abort = new AbortController();
    listSongs(abort.signal).then(
      (songs) => setState({ kind: "ready", songs }),
      (err: unknown) => {
        if (abort.signal.aborted) return;
        setState({
          kind: "failed",
          message: err instanceof Error ? err.message : String(err),
        });
      },
    );
    return () => abort.abort();
  }, [attempt]);

  const retry = useCallback(() => {
    setState({ kind: "loading" });
    setAttempt((n) => n + 1);
  }, []);

  return (
    <>
      <header className="sticky top-0 z-10 flex items-center px-5 py-3 backdrop-blur-lg">
        <span className="font-bold">jamsession</span>
      </header>
      <main className="mx-auto grid max-w-[680px] gap-4 px-5 pt-6 pb-16">
        <h1 className="text-2xl font-bold">Songs</h1>
        {state.kind === "loading" && <p className="text-dim">Loading songs</p>}
        {state.kind === "failed" && (
          <div
            role="alert"
            className="bg-card grid justify-items-start gap-3 rounded-(--radius-card) p-6"
          >
            <p>The songs could not be loaded: {state.message}</p>
            <button
              type="button"
              onClick={retry}
              className="bg-hot text-on-hot cursor-pointer rounded-full px-4 py-1.5 font-medium"
            >
              Try again
            </button>
          </div>
        )}
        {state.kind === "ready" && state.songs.length === 0 && (
          <p className="bg-card text-dim rounded-(--radius-card) p-6">
            No songs yet.
          </p>
        )}
        {state.kind === "ready" && state.songs.length > 0 && (
          <ul className="grid gap-3">
            {state.songs.map((song) => (
              <li
                key={song.id}
                className="bg-card flex items-baseline justify-between gap-4 rounded-(--radius-card) px-6 py-4"
              >
                <span className="font-bold">{song.title}</span>
                <time
                  dateTime={song.createdAt}
                  className="text-faint text-sm whitespace-nowrap"
                >
                  {day.format(new Date(song.createdAt))}
                </time>
              </li>
            ))}
          </ul>
        )}
      </main>
    </>
  );
}
