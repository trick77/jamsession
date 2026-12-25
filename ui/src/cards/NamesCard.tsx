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
  const current = { title: song.title, artist: song.artist, album: song.album }[
    what
  ];
  // Only the title is set directly; an artist or an album may have to be created, which the conversation does.
  const take = (name: string) => {
    if (name === current) return;
    if (what === "title") act(() => takeOver(song.id, { title: name }));
    else if (what === "artist") send(copy.names.artistMessage(name));
    else send(copy.names.albumMessage(name));
  };
  return (
    <Card
      id={cardId(item)}
      what={copy.names.what}
      sub={
        {
          title: copy.names.forTitle,
          artist: copy.names.forArtist,
          album: copy.names.forAlbum,
        }[what]
      }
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
