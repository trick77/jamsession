import { useCallback, useEffect, useMemo, useState } from "react";
import {
  dropTune,
  getStatus,
  say,
  type Mark,
  type Status,
  type Thread,
} from "../api";
import { copy } from "../copy";
import { pageHue } from "../hue";
import { isActive, suggestionsOf } from "../model";
import { PlayerBar } from "../player";
import { Link } from "../route";
import { DropTarget, refusalOf, refusedBy } from "../Tune";
import { useHue } from "../useHue";
import { Composer } from "./Composer";
import { SongContext, type SongContextValue } from "./context";
import { DeleteSong } from "./DeleteSong";
import { Stand } from "./Stand";
import { ThreadView } from "./ThreadView";
import { scrollToEnd, useThread } from "./useThread";

// How often the worker's state is asked for while something is being recorded.
const STATUS_EVERY_MS = 15_000;
// At most this many markers ride along with one message; a further one pushes the oldest out.
const MAX_MARKS = 3;

// The worker's state, read while something is being recorded or listened to: now, with every change of the thread,
// and on a timer, since the worker falling asleep changes nothing in the thread. A failed read is tried again by
// the next.
function useWorkerStatus(active: boolean, thread: Thread | null) {
  const [status, setStatus] = useState<Status | null>(null);
  useEffect(() => {
    if (!active) return;
    const abort = new AbortController();
    const read = () =>
      getStatus(abort.signal).then(setStatus, (err: unknown) => {
        if (!abort.signal.aborted) console.error(err);
      });
    void read();
    const timer = window.setInterval(read, STATUS_EVERY_MS);
    return () => {
      abort.abort();
      window.clearInterval(timer);
    };
  }, [active, thread]);
  return active ? status : null;
}

export function SongPage({ songId }: { songId: string }) {
  const { thread, failed: loadFailed, reload } = useThread(songId);
  // The request that did not go through, kept for "Try again".
  const [failed, setFailed] = useState<(() => Promise<unknown>) | null>(null);
  const [marks, setMarks] = useState<Mark[]>([]);
  // One quiet line about a dropped file: that it is on its way, or why it was refused.
  const [dropped, setDropped] = useState("");

  const act = useCallback(
    (action: () => Promise<unknown>) => {
      setFailed(null);
      action().then(reload, (err: unknown) => {
        console.error(err);
        setFailed(() => action);
      });
    },
    [reload],
  );

  const send = useCallback(
    (text: string, sent: Mark[] = []) => {
      scrollToEnd();
      act(() => say(songId, text, sent));
    },
    [act, songId],
  );

  const follow = useCallback(
    (file: File) => {
      const refusal = refusalOf(file);
      setDropped(refusal);
      if (refusal) return;
      scrollToEnd();
      act(async () => {
        setDropped(copy.tune.sending(file.name));
        try {
          await dropTune(songId, file);
          setDropped("");
        } catch (err) {
          const refused = refusedBy(err);
          setDropped(refused.why);
          if (!refused.final) throw err;
        }
      });
    },
    [act, songId],
  );

  const mark = useCallback((added: Mark) => {
    setMarks((had) =>
      [...had.filter((m) => m.label !== added.label), added].slice(-MAX_MARKS),
    );
  }, []);

  const active =
    thread !== null &&
    (thread.recordings.some(isActive) ||
      thread.tunes.some((t) => t.status === "listening"));
  const status = useWorkerStatus(active, thread);
  useHue(thread ? pageHue(thread.song) : undefined);

  const context = useMemo<SongContextValue | null>(
    () => (thread ? { thread, status, act, send, mark, follow } : null),
    [thread, status, act, send, mark, follow],
  );

  const last = thread?.items.at(-1);
  const suggestions = last?.kind === "assistant" ? suggestionsOf(last) : [];
  const retry = () => {
    if (failed) act(failed);
    else reload();
  };

  return (
    <SongContext.Provider value={context}>
      <div className="top">
        <header className="bar">
          <Link className="mark" to="/">
            {copy.wordmark}
          </Link>
          <DeleteSong songId={songId}>
            <Link className="ghost" to="/">
              {copy.newSong}
            </Link>
          </DeleteSong>
        </header>
        {context && <Stand />}
      </div>
      <main className="place" aria-label={copy.song.place}>
        {!thread && !loadFailed && (
          <p className="quiet" role="status">
            {copy.song.loading}
          </p>
        )}
        {!thread && loadFailed && (
          <p className="quiet" role="status">
            {copy.song.loadFailed}
            <button type="button" className="ghost" onClick={retry}>
              {copy.retry}
            </button>
            <Link className="ghost" to="/">
              {copy.song.back}
            </Link>
          </p>
        )}
        {context && <ThreadView />}
      </main>
      <div className="dock">
        <div className="dock-in">
          <PlayerBar />
          {thread && (failed || loadFailed) && (
            <p className="quiet" role="status">
              {failed ? copy.song.actionFailed : copy.song.reloadFailed}
              <button type="button" className="ghost" onClick={retry}>
                {copy.retry}
              </button>
            </p>
          )}
          {dropped && (
            <p className="quiet" role="status">
              {dropped}
            </p>
          )}
          {thread && (
            <Composer
              marks={marks}
              suggestions={suggestions}
              onUnmark={(gone) =>
                setMarks((had) => had.filter((m) => m.label !== gone.label))
              }
              onSend={(text) => {
                send(text, marks);
                setMarks([]);
              }}
              onTune={follow}
            />
          )}
        </div>
      </div>
      {thread && <DropTarget onFile={follow} />}
    </SongContext.Provider>
  );
}
