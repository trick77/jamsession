import { useEffect, useRef, useState, type KeyboardEvent } from "react";
import { createSong, listSongs, type Song } from "./api";
import { copy } from "./copy";
import { Cover } from "./Cover";
import { hueOf } from "./hue";
import { Library } from "./Library";
import { PlayerBar } from "./player";
import { Link, songPath, useNavigate } from "./route";
import { useHue } from "./useHue";

type Songs =
  { kind: "loading" } | { kind: "failed" } | { kind: "ready"; songs: Song[] };

// Artists by how recently one of their songs was touched.
export function artistsOf(songs: Song[]): string[] {
  const byRecency = [...songs].sort((a, b) =>
    b.updatedAt.localeCompare(a.updatedAt),
  );
  return [...new Set(byRecency.map((s) => s.artist).filter(Boolean))];
}

export function Start() {
  const navigate = useNavigate();
  const [state, setState] = useState<Songs>({ kind: "loading" });
  const [attempt, setAttempt] = useState(0);
  const [text, setText] = useState("");
  // null: the user has not chosen, the most recent artist stands.
  const [picked, setPicked] = useState<string | null>(null);
  const [typed, setTyped] = useState("");
  const [whoOpen, setWhoOpen] = useState(false);
  const [creating, setCreating] = useState(false);
  const [failed, setFailed] = useState(false);
  const idea = useRef<HTMLTextAreaElement>(null);

  useEffect(() => {
    const abort = new AbortController();
    listSongs(abort.signal).then(
      (songs) => setState({ kind: "ready", songs }),
      (err: unknown) => {
        if (abort.signal.aborted) return;
        console.error(err);
        setState({ kind: "failed" });
      },
    );
    return () => abort.abort();
  }, [attempt]);

  const artists = state.kind === "ready" ? artistsOf(state.songs) : [];
  const who = picked ?? artists[0] ?? "";
  useHue(who ? hueOf(who) : null);

  const begin = async () => {
    const said = text.trim();
    if (!said || creating) return;
    setCreating(true);
    setFailed(false);
    try {
      const song = await createSong(said, who);
      navigate(songPath(song.id));
    } catch (err) {
      console.error(err);
      setFailed(true);
      setCreating(false);
    }
  };

  const onKeyDown = (e: KeyboardEvent) => {
    if (e.key !== "Enter" || e.shiftKey || e.nativeEvent.isComposing) return;
    e.preventDefault();
    void begin();
  };

  const pick = (name: string) => {
    setPicked(name);
    setTyped("");
    setWhoOpen(false);
  };

  return (
    <>
      <div className="top">
        <header className="bar">
          <Link className="mark" to="/">
            {copy.wordmark}
          </Link>
        </header>
      </div>
      <main className="place calm" aria-label={copy.start.place}>
        <div className="card ask">
          <label htmlFor="idea">{copy.start.question}</label>
          <textarea
            id="idea"
            ref={idea}
            rows={2}
            placeholder={copy.start.placeholder}
            value={text}
            onChange={(e) => setText(e.target.value)}
            onKeyDown={onKeyDown}
          />
          <div className="ask-row">
            <button
              type="button"
              className="ghost"
              aria-expanded={whoOpen}
              onClick={() => setWhoOpen((open) => !open)}
            >
              {copy.start.by} <b>{who || copy.start.byOpen}</b>
            </button>
            {whoOpen && (
              <>
                {artists.map((name) => (
                  <button
                    key={name}
                    type="button"
                    className="chip"
                    aria-pressed={name === who}
                    onClick={() => pick(name)}
                  >
                    {name}
                  </button>
                ))}
                <button
                  type="button"
                  className="chip"
                  aria-pressed={who === ""}
                  onClick={() => pick("")}
                >
                  {copy.start.byNobody}
                </button>
                <input
                  className="chip"
                  aria-label={copy.start.byNewLabel}
                  placeholder={copy.start.byNew}
                  value={typed}
                  maxLength={80}
                  onChange={(e) => {
                    setTyped(e.target.value);
                    setPicked(e.target.value.trim());
                  }}
                  onKeyDown={(e) => {
                    if (e.key !== "Enter") return;
                    e.preventDefault();
                    setWhoOpen(false);
                    idea.current?.focus();
                  }}
                />
              </>
            )}
            <button
              type="button"
              className="send"
              aria-label={copy.start.send}
              disabled={!text.trim() || creating}
              onClick={() => void begin()}
            >
              ↑
            </button>
          </div>
          {failed && (
            <p className="quiet" role="status">
              {copy.start.createFailed}
              <button
                type="button"
                className="ghost"
                onClick={() => void begin()}
              >
                {copy.retry}
              </button>
            </p>
          )}
        </div>
        <div className="chips" aria-label={copy.start.ideasLabel} role="group">
          {copy.start.ideas.map((example) => (
            <button
              key={example}
              type="button"
              className="chip"
              onClick={() => {
                setText(example);
                idea.current?.focus();
              }}
            >
              {example}
            </button>
          ))}
        </div>
        {state.kind === "loading" && (
          <p className="quiet" role="status">
            {copy.start.loading}
          </p>
        )}
        {state.kind === "failed" && (
          <p className="quiet" role="status">
            {copy.start.loadFailed}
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
          </p>
        )}
        {state.kind === "ready" && state.songs.length === 0 && (
          <div className="empty">
            <div className="mx-auto w-24 overflow-hidden rounded-2xl opacity-80">
              <Cover seed={copy.wordmark} title="" />
            </div>
            <b>{copy.start.emptyTitle}</b>
            <p>{copy.start.emptyText}</p>
          </div>
        )}
        {state.kind === "ready" && state.songs.length > 0 && (
          <Library songs={state.songs} />
        )}
      </main>
      <div className="dock">
        <div className="dock-in">
          <PlayerBar />
        </div>
      </div>
    </>
  );
}
