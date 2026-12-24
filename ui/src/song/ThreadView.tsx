import { cancel, type Item } from "../api";
import { LyricsCard } from "../cards/LyricsCard";
import { NamesCard } from "../cards/NamesCard";
import { NoteCard } from "../cards/NoteCard";
import { RecordingCard } from "../cards/RecordingCard";
import { StyleCard } from "../cards/StyleCard";
import { copy } from "../copy";
import { marksOf } from "../model";
import { useSong } from "./context";

function Entry({ item }: { item: Item }) {
  switch (item.kind) {
    case "user":
      return (
        <div className="me">
          <div className="bubble">
            {marksOf(item).map((mark, i) => (
              <span className="mk" key={i}>
                {mark.label}
              </span>
            ))}
            {item.text}
          </div>
        </div>
      );
    case "assistant":
      return <p className="ai">{item.text}</p>;
    case "names":
      return <NamesCard item={item} />;
    case "lyrics":
      return <LyricsCard item={item} />;
    case "style":
      return <StyleCard item={item} />;
    case "recording":
      return <RecordingCard item={item} />;
    case "note":
      return <NoteCard item={item} />;
    default:
      // A kind a newer server knows and this page does not.
      return null;
  }
}

// The conversation in order. While the user's message is the last word, an answer is being written.
export function ThreadView() {
  const { thread, act } = useSong();
  const pending = thread.items.at(-1)?.kind === "user";
  return (
    <>
      {thread.items.map((item) => (
        <Entry key={item.id} item={item} />
      ))}
      {pending && (
        <div className="quiet">
          <span
            className="typing"
            role="status"
            aria-label={copy.thread.typing}
          >
            <i />
            <i />
            <i />
          </span>
          <button
            type="button"
            className="ghost"
            aria-label={copy.thread.cancelAnswer}
            onClick={() => act(() => cancel(thread.song.id))}
          >
            {copy.cancel}
          </button>
        </div>
      )}
    </>
  );
}
