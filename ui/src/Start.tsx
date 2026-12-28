import {
  useCallback,
  useEffect,
  useRef,
  useState,
  type KeyboardEvent,
} from "react";
import {
  artists as listArtists,
  cancel,
  createSong,
  dropTune,
  ideas as listIdeas,
  listSongs,
  savedSheets,
  type Artist,
  type IdeaSet,
  type Sheet,
  type Song,
} from "./api";
import { copy } from "./copy";
import { Cover } from "./Cover";
import { artistHue, hueOf } from "./hue";
import { Library } from "./Library";
import { PlayerBar } from "./player";
import { Link, songPath, useNavigate } from "./route";
import { DropTarget, refusalOf, refusedBy, TunePicker } from "./Tune";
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

// Who a new song can be by: the artists with songs, the most recently touched first, then those without any.
export function whoList(songs: Song[], known: Artist[]): string[] {
  return [...new Set([...artistsOf(songs), ...known.map((a) => a.name)])];
}

// Adds 'in the style of "name"' to what is typed, or takes it out again.
export function toggleStyle(text: string, name: string): string {
  const phrase = copy.start.inStyle(name);
  if (!text.includes(phrase)) return `${text.trimEnd()} ${phrase}`.trimStart();
  return text
    .replace(phrase, "")
    .replace(/\s{2,}/g, " ")
    .trim();
}

// artist: the name the address asks a new song to go under.
export function Start(props: { artist?: string }) {
  const navigate = useNavigate();
  const [state, setState] = useState<Songs>({ kind: "loading" });
  const [attempt, setAttempt] = useState(0);
  const [known, setKnown] = useState<Artist[]>([]);
  const [sheets, setSheets] = useState<Sheet[]>([]);
  const [examples, setExamples] = useState<string[]>([]);
  const [text, setText] = useState("");
  // null: the user has not chosen, the most recent artist stands.
  const [picked, setPicked] = useState<string | null>(props.artist ?? null);
  const [typed, setTyped] = useState("");
  const [whoOpen, setWhoOpen] = useState(false);
  const [creating, setCreating] = useState(false);
  const [failed, setFailed] = useState(false);
  // The recording whose tune the song is to follow, sent once the song is there.
  const [tune, setTune] = useState<File | null>(null);
  // Why a file was not taken.
  const [refused, setRefused] = useState("");
  // The song that was started while its tune is not through yet: what is left to do is about this one.
  const [begun, setBegun] = useState<Song | null>(null);
  // Gives up what is being sent right now.
  const sending = useRef<AbortController | null>(null);
  const idea = useRef<HTMLTextAreaElement>(null);

  // Sending a file takes a while; whoever went elsewhere meanwhile is not fetched back.
  const here = useRef(false);
  useEffect(() => {
    here.current = true;
    return () => {
      here.current = false;
    };
  }, []);

  const hold = useCallback(
    (file: File) => {
      // What is being sent stays what it was.
      if (creating) return;
      const refusal = refusalOf(file);
      setRefused(refusal);
      if (refusal) return;
      setTune(file);
      idea.current?.focus();
    },
    [creating],
  );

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

  // What the field can do without: the artists that have no song yet, and the styles kept for later. A read
  // that fails leaves them out.
  useEffect(() => {
    const abort = new AbortController();
    const quiet = (err: unknown) => {
      if (!abort.signal.aborted) console.error(err);
    };
    listArtists(abort.signal).then((rows) => setKnown(rows ?? []), quiet);
    savedSheets(abort.signal).then((rows) => setSheets(rows ?? []), quiet);
    return () => abort.abort();
  }, []);

  // The ideas of last time at once; where newer ones are being written, those take their place when they are
  // there. That wait is long and a phone that sleeps drops it: what was missed is read when the page is back.
  useEffect(() => {
    const abort = new AbortController();
    let missed = false;
    const show = (set: IdeaSet) => {
      setExamples(set.ideas ?? []);
      return set;
    };
    const load = () => {
      listIdeas(abort.signal)
        .then(show)
        .then((set) =>
          set.refreshing ? listIdeas(abort.signal, set.seq).then(show) : set,
        )
        .catch((err: unknown) => {
          if (abort.signal.aborted) return;
          console.error(err);
          missed = true;
        });
    };
    const back = () => {
      if (document.visibilityState !== "visible" || !missed) return;
      missed = false;
      load();
    };
    load();
    document.addEventListener("visibilitychange", back);
    return () => {
      document.removeEventListener("visibilitychange", back);
      abort.abort();
    };
  }, []);

  const artists = whoList(state.kind === "ready" ? state.songs : [], known);
  const who = picked ?? artists[0] ?? "";
  const whoKnown = known.find((a) => a.name === who);
  useHue(who ? (whoKnown ? artistHue(whoKnown) : hueOf(who)) : null);

  // Runs what starts the song and goes there, or says that it did not work.
  const go = async (starting: (signal: AbortSignal) => Promise<Song>) => {
    const abort = new AbortController();
    sending.current = abort;
    setCreating(true);
    setFailed(false);
    setRefused("");
    try {
      const song = await starting(abort.signal);
      if (here.current && !abort.signal.aborted) navigate(songPath(song.id));
    } catch (err) {
      // Given up for goOn, which says itself how it went.
      if (abort.signal.aborted) return;
      console.error(err);
      setRefused(refusedBy(err).why);
      setFailed(true);
      setCreating(false);
    }
  };

  // The song still waits for the tune it was promised: that ends, whether its file is on the way or stuck.
  const goOn = (song: Song) => {
    sending.current?.abort();
    setTune(null);
    void go(async () => {
      await cancel(song.id, "tune");
      return song;
    });
  };

  const begin = () => {
    const said = text.trim();
    if (!said || creating) return;
    if (begun && !tune) {
      goOn(begun);
      return;
    }
    void go(async (signal) => {
      const song = begun ?? (await createSong(said, who, tune !== null));
      if (tune) {
        setBegun(song);
        await dropTune(song.id, tune, signal);
      }
      return song;
    });
  };

  const onKeyDown = (e: KeyboardEvent) => {
    if (e.key !== "Enter" || e.shiftKey || e.nativeEvent.isComposing) return;
    e.preventDefault();
    begin();
  };

  const pick = (name: string) => {
    setPicked(name);
    setTyped("");
    setWhoOpen(false);
  };

  const without = begun && tune && (
    <button type="button" className="ghost" onClick={() => goOn(begun)}>
      {copy.tune.startWithout}
    </button>
  );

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
            // A song that was started keeps its sentence.
            readOnly={begun !== null}
            onChange={(e) => setText(e.target.value)}
            onKeyDown={onKeyDown}
          />
          {tune && (
            <div className="marks">
              <button
                type="button"
                aria-label={copy.tune.remove(tune.name)}
                disabled={creating}
                onClick={() => setTune(null)}
              >
                ♪ {tune.name}
              </button>
            </div>
          )}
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
            <TunePicker className="ghost" disabled={creating} onFile={hold}>
              {copy.tune.add}
            </TunePicker>
            <button
              type="button"
              className="send"
              aria-label={copy.start.send}
              disabled={!text.trim() || creating}
              onClick={begin}
            >
              ↑
            </button>
          </div>
          {creating && tune && (
            <p className="quiet" role="status">
              {copy.tune.sending(tune.name)}
              {without}
            </p>
          )}
          {refused && (
            <p className="quiet" role="status">
              {refused}
            </p>
          )}
          {failed && (
            <p className="quiet" role="status">
              {begun ? copy.tune.startFailed : copy.start.createFailed}
              <button type="button" className="ghost" onClick={begin}>
                {copy.retry}
              </button>
              {without}
            </p>
          )}
        </div>
        {examples.length > 0 && (
          <div
            className="chips"
            aria-label={copy.start.ideasLabel}
            role="group"
          >
            {examples.map((example) => (
              <button
                key={example}
                type="button"
                className="chip"
                disabled={begun !== null}
                onClick={() => {
                  setText(example);
                  idea.current?.focus();
                }}
              >
                {example}
              </button>
            ))}
          </div>
        )}
        {sheets.length > 0 && (
          <div className="kept" role="group" aria-label={copy.start.sheets}>
            <span>{copy.start.sheets}</span>
            {sheets.map((sheet) => (
              <button
                key={sheet.id}
                type="button"
                className="chip"
                disabled={begun !== null}
                aria-pressed={text.includes(copy.start.inStyle(sheet.name))}
                onClick={() => {
                  setText((had) => toggleStyle(had, sheet.name));
                  idea.current?.focus();
                }}
              >
                {sheet.name}
              </button>
            ))}
          </div>
        )}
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
      <DropTarget onFile={hold} />
    </>
  );
}
