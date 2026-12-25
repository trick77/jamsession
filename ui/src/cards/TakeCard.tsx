import { useState } from "react";
import {
  downloadUrl,
  rate,
  use as takeOver,
  type Item,
  type Recording,
  type Take,
} from "../api";
import { copy } from "../copy";
import { clock, facts } from "../format";
import { cardId, isActive, planOf, staleness } from "../model";
import { usePlayer, usePlayerState, type Track } from "../player";
import { useSong } from "../song/context";
import { Badge, Card, Current, MainAction } from "./Card";
import { Wave } from "./Wave";

// A recording that can be heard: the first such take, the others behind "n weitere anhören".
export function TakeCard(props: {
  item: Item;
  recording: Recording;
  // The recording's takes that have audio; at least one.
  takes: Take[];
  // One quiet line when the recording ended before all its takes were made.
  rest?: string;
}) {
  const { thread, act, send, mark } = useSong();
  const { recording, takes } = props;
  const song = thread.song;
  const player = usePlayer();
  const [selectedId, setSelectedId] = useState(takes[0].id);
  const [more, setMore] = useState(false);
  const [compare, setCompare] = useState(false);
  const selected = takes.find((t) => t.id === selectedId) ?? takes[0];
  const loaded = usePlayerState((s) => s.track?.takeId === selected.id);
  const playing = usePlayerState((s) => s.playing) && loaded;

  const numberOf = (take: Take) => recording.takes.indexOf(take) + 1;
  const trackOf = (take: Take): Track => ({
    takeId: take.id,
    songId: song.id,
    title: song.title || copy.untitled,
    coverId: song.coverId,
    label: copy.take.name(numberOf(take)),
    seconds: take.seconds,
  });

  const seek = (fraction: number) => {
    const length = loaded ? player.get().duration : selected.seconds;
    player.playAt(trackOf(selected), fraction * length);
  };

  // Comparing keeps the place in the song; otherwise a take that replaces the one playing starts over.
  const pick = (take: Take) => {
    setSelectedId(take.id);
    if (take.id === selected.id) return;
    const now = player.get();
    const here = takes.some((t) => t.id === now.track?.takeId);
    if (!here) return;
    if (compare) player.playAt(trackOf(take), now.time);
    else if (now.playing) player.playAt(trackOf(take), 0);
  };

  const markMoment = () => {
    const seconds = Math.floor(player.get().time);
    mark({
      kind: "moment",
      ref: selected.id,
      seconds,
      label: copy.take.moment(numberOf(selected), clock(seconds)),
    });
  };

  const setRating = (value: 1 | -1) =>
    act(() => rate(selected.id, selected.rating === value ? 0 : value));

  const stale = staleness(song, recording);
  let main = (
    <Current
      current={song.takeId === selected.id}
      onUse={() => act(() => takeOver(song.id, { takeId: selected.id }))}
    />
  );
  if (stale) {
    main = thread.recordings.some(isActive) ? (
      <Badge calm>{copy.take.again}</Badge>
    ) : (
      <MainAction onClick={() => send(copy.take.recordAgainMessage)}>
        {copy.take.recordAgain}
      </MainAction>
    );
  }
  let sub = copy.take.of(numberOf(selected), recording.takes.length);
  if (stale === "lyrics") sub = copy.take.staleLyrics;
  if (stale === "style") sub = copy.take.staleStyle;

  const lead =
    selected === takes[0] && takes.length > 1
      ? copy.take.best(takes.length)
      : copy.take.name(numberOf(selected));

  return (
    <Card
      id={cardId(props.item)}
      what={copy.take.what}
      sub={sub}
      warn={stale !== null}
      main={main}
      secondary={
        <>
          {takes.length > 1 && (
            <button
              type="button"
              className="ghost"
              aria-expanded={more}
              onClick={() => setMore((m) => !m)}
            >
              {copy.take.others(takes.length - 1)}
            </button>
          )}
          <a className="ghost" href={downloadUrl(selected.id)} download>
            {copy.take.download}
          </a>
        </>
      }
      details={
        <p>
          {copy.take.details(
            clock(selected.seconds),
            selected.seed,
            facts(planOf(selected)),
          )}
        </p>
      }
    >
      <div className="player">
        <button
          type="button"
          className="playbtn"
          aria-pressed={playing}
          aria-label={
            playing
              ? copy.player.pause
              : copy.take.play(copy.take.name(numberOf(selected)))
          }
          onClick={() => player.toggle(trackOf(selected))}
        />
        <Wave takeId={selected.id} seed={selected.seed} onSeek={seek} />
        <span className="note tabular-nums">{clock(selected.seconds)}</span>
      </div>
      <div className="why">
        <p className="note">
          {lead}
          {selected.reason && (
            <>
              {": "}
              <b>{selected.reason}</b>
            </>
          )}
          .
        </p>
        <button
          type="button"
          className="ghost"
          disabled={!loaded}
          title={copy.take.markMomentHint}
          onClick={markMoment}
        >
          {copy.take.markMoment}
        </button>
        <span className="rate" role="group" aria-label={copy.take.rating}>
          <button
            type="button"
            aria-pressed={selected.rating === 1}
            onClick={() => setRating(1)}
          >
            {copy.take.keep}
          </button>
          <button
            type="button"
            aria-pressed={selected.rating === -1}
            onClick={() => setRating(-1)}
          >
            {copy.take.drop}
          </button>
        </span>
      </div>
      {props.rest && <p className="note">{props.rest}</p>}
      {more && (
        <>
          <div className="takes">
            {takes.map((take) => (
              <button
                key={take.id}
                type="button"
                className={take.rating === -1 ? "tk drop" : "tk"}
                aria-pressed={take.id === selected.id}
                onClick={() => pick(take)}
              >
                <b>{copy.take.name(numberOf(take))}</b>
                <span>
                  {[clock(take.seconds), take.reason]
                    .filter(Boolean)
                    .join(", ")}
                </span>
              </button>
            ))}
          </div>
          <div className="why">
            <button
              type="button"
              className="ghost"
              aria-pressed={compare}
              onClick={() => setCompare((c) => !c)}
            >
              {copy.take.compare}
            </button>
            {compare && <p className="note">{copy.take.comparing}</p>}
          </div>
        </>
      )}
    </Card>
  );
}
