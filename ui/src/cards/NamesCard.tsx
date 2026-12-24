import { use as takeOver, type Item } from "../api";
import { copy } from "../copy";
import { cardId, namesOf } from "../model";
import { useSong } from "../song/context";
import { Badge, Card } from "./Card";

// Suggestions as chips; tapping one takes it.
export function NamesCard({ item }: { item: Item }) {
  const { thread, act, send } = useSong();
  const { what, names } = namesOf(item);
  const song = thread.song;
  const current = what === "title" ? song.title : song.artist;
  const take = (name: string) => {
    if (name === current) return;
    if (what === "title") act(() => takeOver(song.id, { title: name }));
    else send(copy.names.artistMessage(name));
  };
  return (
    <Card
      id={cardId(item)}
      what={copy.names.what}
      sub={what === "title" ? copy.names.forTitle : copy.names.forArtist}
      main={names.includes(current) ? <Badge>{copy.current}</Badge> : undefined}
    >
      <div className="chips">
        {names.map((name) => (
          <button
            key={name}
            type="button"
            className="chip"
            aria-pressed={name === current}
            onClick={() => take(name)}
          >
            {name}
          </button>
        ))}
      </div>
    </Card>
  );
}
