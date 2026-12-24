import type { Item } from "../api";
import { copy } from "../copy";
import { cardId, isActive } from "../model";
import { useSong } from "../song/context";
import { Card, MainAction } from "./Card";
import { ProgressCard } from "./ProgressCard";
import { TakeCard } from "./TakeCard";

// A recording is the Fortschritt card while it is made and the Aufnahme card once it can be heard.
export function RecordingCard({ item }: { item: Item }) {
  const { thread, send } = useSong();
  const recording = thread.recordings.find((r) => r.id === item.ref);
  if (!recording) return null;
  if (isActive(recording)) {
    return <ProgressCard item={item} recording={recording} />;
  }
  if (recording.status === "cancelled") {
    return (
      <p className="quiet" id={cardId(item)}>
        {copy.recording.cancelled}
      </p>
    );
  }
  const takes = recording.takes.filter((t) => t.hasAudio);
  if (recording.status === "failed" || takes.length === 0) {
    return (
      <Card
        id={cardId(item)}
        what={copy.take.what}
        main={
          <MainAction onClick={() => send(copy.recording.retryMessage)}>
            {copy.retry}
          </MainAction>
        }
      >
        <p className="prose">{copy.recording.failed}</p>
      </Card>
    );
  }
  return <TakeCard item={item} recording={recording} takes={takes} />;
}
