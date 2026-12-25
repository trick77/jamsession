import type { Item } from "../api";
import { copy } from "../copy";
import {
  cardId,
  findLast,
  isActive,
  itemFor,
  namesOf,
  staleness,
  versionOf,
} from "../model";
import { useSong } from "./context";

// Scrolls to an item's card and lights it up for a moment.
function jump(item: Item) {
  const card = document.getElementById(cardId(item));
  if (!card) return;
  card.scrollIntoView({ block: "start" });
  card.classList.add("flash");
  window.setTimeout(() => card.classList.remove("flash"), 1200);
}

function Part(props: {
  label: string;
  value: string;
  to?: Item;
  warn?: boolean;
}) {
  const to = props.to;
  return (
    <button
      type="button"
      className={props.warn ? "part warn" : "part"}
      disabled={!to}
      onClick={() => to && jump(to)}
    >
      <small>{props.label}</small>
      <span>{props.value}</span>
    </button>
  );
}

// What counts of a song, at the top of its page; each part leads to its card.
export function Stand() {
  const { thread } = useSong();
  const song = thread.song;
  const titles = findLast(
    thread.items,
    (i) => i.kind === "names" && namesOf(i).what === "title",
  );
  const lyrics = versionOf(thread.lyrics, song.lyricsId);
  const style = versionOf(thread.styles, song.styleId);

  const active = thread.recordings.find(isActive);
  const chosen = song.takeId
    ? thread.recordings.find((r) => r.takes.some((t) => t.id === song.takeId))
    : undefined;
  const shown =
    active ??
    chosen ??
    // A stopped recording with something to hear is a card to go to as well.
    findLast(
      thread.recordings,
      (r) => r.status === "done" || r.takes.some((t) => t.hasAudio),
    );
  const stale = !active && chosen ? staleness(song, chosen) !== null : false;
  let recording = copy.stand.none;
  if (active) recording = copy.stand.recording;
  else if (stale) recording = copy.stand.stale;
  else if (chosen) {
    recording = copy.take.of(
      chosen.takes.findIndex((t) => t.id === song.takeId) + 1,
      chosen.takes.length,
    );
  }

  return (
    <nav className="stand" aria-label={copy.stand.label}>
      <button
        type="button"
        className="stand-title"
        disabled={!titles}
        onClick={() => titles && jump(titles)}
      >
        {song.title || copy.untitled}
      </button>
      <Part
        label={copy.lyrics.what}
        value={lyrics ? copy.version(lyrics) : copy.stand.none}
        to={itemFor(thread, "lyrics", song.lyricsId)}
      />
      <Part
        label={copy.style.what}
        value={style ? copy.version(style) : copy.stand.none}
        to={itemFor(thread, "style", song.styleId)}
      />
      <Part
        label={copy.take.what}
        value={recording}
        warn={stale}
        to={shown && itemFor(thread, "recording", shown.id)}
      />
    </nav>
  );
}
