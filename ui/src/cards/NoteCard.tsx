import type { Item } from "../api";
import { copy } from "../copy";
import { cardId, fixOf, marksOf } from "../model";
import { useSong } from "../song/context";
import { Card, MainAction } from "./Card";

// A problem in plain words and the one fix it proposes.
export function NoteCard({ item }: { item: Item }) {
  const { send } = useSong();
  const fix = fixOf(item);
  return (
    <Card
      id={cardId(item)}
      what={copy.note.what}
      main={
        fix ? (
          // The fix is about the same lines and moments as the message it retries.
          <MainAction onClick={() => send(fix, marksOf(item))}>
            {copy.retry}
          </MainAction>
        ) : undefined
      }
    >
      <p className="prose">{item.text}</p>
    </Card>
  );
}
