import { cancel, type Item } from "../api";
import { CoverCard } from "../cards/CoverCard";
import { LyricsCard } from "../cards/LyricsCard";
import { SheetCard } from "../cards/SheetCard";
import { NamesCard } from "../cards/NamesCard";
import { NoteCard } from "../cards/NoteCard";
import { RecordingCard } from "../cards/RecordingCard";
import { StyleCard } from "../cards/StyleCard";
import { TuneCard } from "../cards/TuneCard";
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
    case "cover":
      return <CoverCard item={item} />;
    case "sheet":
      return <SheetCard item={item} />;
    case "tune":
      return <TuneCard item={item} />;
    default:
      // A kind a newer server knows and this page does not.
      return null;
  }
}

// The conversation in order. Whether an answer is being written is the server's word: cards of the running turn
// may already be there, and a user's message at the end may get no answer.
export function ThreadView() {
  const { thread, act } = useSong();
  return (
    <>
      {thread.items.map((item) => (
        <Entry key={item.id} item={item} />
      ))}
      {thread.answering && (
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
            onClick={() => act(() => cancel(thread.song.id, "answer"))}
          >
            {copy.cancel}
          </button>
        </div>
      )}
    </>
  );
}
