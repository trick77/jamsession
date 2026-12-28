import { coverImageUrl, type Item } from "../api";
import { copy } from "../copy";
import {
  cardId,
  findLast,
  isActive,
  isMaking,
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
  // Something else in the Stand says the same or matters more; on a phone this part makes room.
  tucked?: boolean;
  // The value is a file's name, cut where it gets long.
  named?: boolean;
}) {
  const to = props.to;
  const classes = ["part"];
  if (props.warn) classes.push("warn");
  if (props.tucked) classes.push("tucked");
  if (props.named) classes.push("named");
  return (
    <button
      type="button"
      className={classes.join(" ")}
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
  const stale = !active && chosen ? staleness(thread, chosen) !== null : false;
  let recording = copy.stand.none;
  if (active) recording = copy.stand.recording;
  else if (stale) recording = copy.stand.stale;
  else if (chosen) {
    recording = copy.take.of(
      chosen.takes.findIndex((t) => t.id === song.takeId) + 1,
      chosen.takes.length,
    );
  }

  const making = thread.covers.find(isMaking);
  const coverItem = song.coverId
    ? itemFor(thread, "cover", song.coverId)
    : undefined;

  // Most songs have no tune, so its part is there only when there is one.
  const tune =
    thread.tunes.find((t) => t.id === song.tuneId) ??
    findLast(thread.tunes, (t) => t.status === "listening");

  let cover = copy.stand.none;
  if (song.coverId) cover = copy.stand.coverChosen;
  else if (making) cover = copy.stand.coverMaking;

  return (
    <nav className="stand" aria-label={copy.stand.label}>
      {song.coverId && (
        <button
          type="button"
          className="thumb"
          aria-label={copy.stand.toCover}
          disabled={!coverItem}
          onClick={() => coverItem && jump(coverItem)}
        >
          <img src={coverImageUrl(song.coverId)} alt="" />
        </button>
      )}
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
      {tune && (
        <Part
          label={copy.tune.what}
          value={tune.id === song.tuneId ? tune.name : copy.stand.tuneListening}
          named={tune.id === song.tuneId}
          to={itemFor(thread, "tune", tune.id)}
        />
      )}
      <Part
        label={copy.cover.what}
        value={cover}
        tucked={song.coverId !== "" || (tune !== undefined && !making)}
        to={coverItem ?? (making && itemFor(thread, "cover", making.id))}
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
