import { cancel, type Item, type Recording } from "../api";
import { copy } from "../copy";
import { awaitedTune, cardId } from "../model";
import { useSong } from "../song/context";
import { Badge, Card } from "./Card";

const STAGES = ["plan", "music", "polish"] as const;

// Work in progress, in plain words: which step, how far, which take of how many.
export function ProgressCard(props: { item: Item; recording: Recording }) {
  const { thread, status, act } = useSong();
  const takes = props.recording.takes;
  const running = takes.find((t) => t.status === "running");
  const next = running ?? takes.find((t) => t.status === "queued");
  const number = next ? takes.indexOf(next) + 1 : takes.length;
  const at = running
    ? STAGES.indexOf(running.stage as (typeof STAGES)[number])
    : -1;
  const worker = status?.worker;
  const waits = !running || worker === "away" || worker === "loading";
  const percent = Math.round(
    Math.min(1, Math.max(0, running?.fraction ?? 0)) * 100,
  );
  let note = copy.progress.queued;
  if (worker === "away") note = copy.progress.away;
  else if (worker === "loading") note = copy.progress.loading;
  else if (awaitedTune(thread, props.recording)) note = copy.progress.tune;
  else if (running) note = copy.progress.running(number, takes.length);
  return (
    <Card
      id={cardId(props.item)}
      what={copy.progress.what}
      sub={copy.take.what}
      main={
        <Badge calm>{waits ? copy.progress.waits : copy.progress.runs}</Badge>
      }
      secondary={
        <button
          type="button"
          className="ghost"
          onClick={() => act(() => cancel(thread.song.id, "recording"))}
        >
          {copy.cancel}
        </button>
      }
      details={
        <>
          <p>{copy.progress.plan(takes.length)}</p>
          {/* The count includes the recording this card shows. */}
          {status && status.waiting > 1 && (
            <p>{copy.progress.ahead(status.waiting - 1)}</p>
          )}
        </>
      }
    >
      <ol className="steps">
        {STAGES.map((stage, i) => (
          <li
            key={stage}
            className={i < at ? "done" : i === at ? "now-step" : undefined}
            aria-current={i === at ? "step" : undefined}
          >
            {copy.progress.steps[stage]}
          </li>
        ))}
      </ol>
      <div
        className={waits ? "meter wait" : "meter"}
        role="progressbar"
        aria-label={copy.progress.what}
        aria-valuemin={0}
        aria-valuemax={100}
        aria-valuenow={percent}
      >
        <i style={{ width: `${percent}%` }} />
      </div>
      <p className="note">{note}</p>
    </Card>
  );
}
