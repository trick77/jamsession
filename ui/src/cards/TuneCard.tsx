import {
  cancel,
  say,
  setOctaves,
  use as takeOver,
  type Item,
  type Tune,
} from "../api";
import { copy } from "../copy";
import { facts, feel } from "../format";
import { awaitedTune, cardId } from "../model";
import { useSong } from "../song/context";
import { scrollToEnd } from "../song/useThread";
import { TunePicker } from "../Tune";
import { Badge, Card, Current } from "./Card";

const MAX_OCTAVES = 2;

// A recording the user dropped, whose melody the song follows.
export function TuneCard({ item }: { item: Item }) {
  const { thread, follow } = useSong();
  const tune = thread.tunes.find((t) => t.id === item.ref);
  if (!tune) return null;
  switch (tune.status) {
    case "listening":
      return <Listening item={item} tune={tune} />;
    case "ready":
      return <Ready item={item} tune={tune} />;
    case "cancelled":
      return (
        <p className="quiet" id={cardId(item)}>
          {copy.tune.cancelled(tune.name)}
        </p>
      );
    default:
      return (
        <Card
          id={cardId(item)}
          what={copy.tune.what}
          sub={tune.name}
          main={
            <TunePicker className="main" onFile={follow}>
              {copy.tune.another}
            </TunePicker>
          }
        >
          <p className="prose">{copy.tune.failed}</p>
        </Card>
      );
  }
}

function Listening({ item, tune }: { item: Item; tune: Tune }) {
  const { thread, status, act } = useSong();
  const worker = status?.worker;
  const waits = worker === "away" || worker === "loading";
  let note = copy.tune.listeningNote;
  if (worker === "away") note = copy.tune.away;
  else if (worker === "loading") note = copy.tune.loading;
  return (
    <Card
      id={cardId(item)}
      what={copy.tune.what}
      sub={tune.name}
      main={
        <Badge calm>{waits ? copy.progress.waits : copy.progress.runs}</Badge>
      }
      secondary={
        <button
          type="button"
          className="ghost"
          onClick={() => act(() => cancel(thread.song.id, "tune", tune.id))}
        >
          {copy.tune.stop}
        </button>
      }
    >
      {!waits && (
        <div className="quiet">
          <span className="typing" aria-hidden="true">
            <i />
            <i />
            <i />
          </span>
          <span role="status">{copy.tune.listening}</span>
        </div>
      )}
      <p className="note">{note}</p>
      {thread.recordings.some((r) => awaitedTune(thread, r) === tune) && (
        <p className="note">{copy.tune.heldUp}</p>
      )}
    </Card>
  );
}

function Ready({ item, tune }: { item: Item; tune: Tune }) {
  const { thread, act } = useSong();
  const songId = thread.song.id;
  const current = thread.song.tuneId === tune.id;
  const sounds = feel(tune);
  const values = facts({
    bpm: tune.bpm,
    keyscale: tune.keyscale,
    beats: tune.beats,
  });

  const recordWithout = () => {
    scrollToEnd();
    act(async () => {
      await takeOver(songId, { noTune: true });
      await say(songId, copy.take.recordAgainMessage);
    });
  };
  const shift = (by: 1 | -1) =>
    act(() => setOctaves(songId, tune.octaves + by));

  return (
    <Card
      id={cardId(item)}
      what={copy.tune.what}
      sub={tune.name}
      main={
        <Current
          current={current}
          onUse={() => act(() => takeOver(songId, { tuneId: tune.id }))}
        />
      }
      secondary={
        // Only the current one is on the song and can be taken off it.
        current && (
          <button type="button" className="ghost" onClick={recordWithout}>
            {copy.tune.without}
          </button>
        )
      }
      details={
        values || current ? (
          <>
            {values && <p>{values}</p>}
            {/* The server changes the current tune only. */}
            {current && (
              <div className="why" role="group" aria-label={copy.tune.pitch}>
                <p>{copy.tune.octaves(tune.octaves)}</p>
                <button
                  type="button"
                  className="ghost"
                  disabled={tune.octaves <= -MAX_OCTAVES}
                  onClick={() => shift(-1)}
                >
                  {copy.tune.lower}
                </button>
                <button
                  type="button"
                  className="ghost"
                  disabled={tune.octaves >= MAX_OCTAVES}
                  onClick={() => shift(1)}
                >
                  {copy.tune.higher}
                </button>
              </div>
            )}
          </>
        ) : undefined
      }
    >
      {sounds && <p className="prose">{sounds}</p>}
      {current && <p className="note">{copy.tune.follows}</p>}
    </Card>
  );
}
