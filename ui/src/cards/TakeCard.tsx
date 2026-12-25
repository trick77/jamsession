import { useEffect, useId, useState } from "react";
import {
  downloadUrl,
  rate,
  use as takeOver,
  type Item,
  type Mark,
  type Recording,
  type Take,
} from "../api";
import { copy } from "../copy";
import { clock, facts } from "../format";
import {
  cardId,
  isActive,
  isListening,
  leadTake,
  planOf,
  staleness,
} from "../model";
import { usePlayer, usePlayerState, type Track } from "../player";
import { useSong } from "../song/context";
import { Badge, Card, Current, MainAction } from "./Card";
import { Lines } from "./Lines";
import { Wave } from "./Wave";

// A recording that can be heard: the take the server picked, the others behind "n weitere anhören".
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
  // The take the user chose or started; until then the card follows the server's pick, which may come late.
  const [pickedId, setPickedId] = useState("");
  const [more, setMore] = useState(false);
  const [compare, setCompare] = useState(false);
  const [reading, setReading] = useState(false);
  const linesId = useId();
  const best = leadTake(takes) ?? takes[0];
  const selected = takes.find((t) => t.id === pickedId) ?? best;
  const loaded = usePlayerState((s) => s.track?.takeId === selected.id);
  const playing = usePlayerState((s) => s.playing) && loaded;
  // "From here on" needs a place past the start: from the start it would be a whole new recording.
  const canRetake = usePlayerState(
    (s) => s.track?.takeId === selected.id && Math.floor(s.time) > 0,
  );
  const canRead = selected.align === "done" && selected.lines.length > 0;

  const numberOf = (take: Take) => recording.takes.indexOf(take) + 1;
  const trackOf = (take: Take): Track => ({
    takeId: take.id,
    songId: song.id,
    title: song.title || copy.untitled,
    coverId: song.coverId,
    label: copy.take.name(numberOf(take)),
    seconds: take.seconds,
    lines: take.lines,
  });

  // What the server learnt about a take since it was started reaches the bar too.
  useEffect(() => {
    for (const take of takes) player.sync(trackOf(take));
  });

  // A take that was started stays the one shown, whatever the server picks afterwards.
  const toggle = () => {
    setPickedId(selected.id);
    player.toggle(trackOf(selected));
  };
  const playAt = (seconds: number) => {
    setPickedId(selected.id);
    player.playAt(trackOf(selected), seconds);
  };

  const seek = (fraction: number) => {
    const length = loaded ? player.get().duration : selected.seconds;
    playAt(fraction * length);
  };

  // Comparing keeps the place in the song; otherwise a take that replaces the one playing starts over.
  const pick = (take: Take) => {
    setPickedId(take.id);
    if (take.id === selected.id) return;
    const now = player.get();
    const here = takes.some((t) => t.id === now.track?.takeId);
    if (!here) return;
    if (compare) player.playAt(trackOf(take), now.time);
    else if (now.playing) player.playAt(trackOf(take), 0);
  };

  // The place that plays, as a message carries it.
  const moment = (): Mark => {
    const seconds = Math.floor(player.get().time);
    return {
      kind: "moment",
      ref: selected.id,
      seconds,
      label: copy.take.moment(numberOf(selected), clock(seconds)),
    };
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
  else if (stale === "style") sub = copy.take.staleStyle;
  else if (recording.sourceTakeId) {
    sub = copy.take.retake(sub, clock(recording.keepSeconds));
  }

  // "The best" is the server's word: without its reason the take is only the first one made.
  const lead =
    selected === best && takes.length > 1 && best.reason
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
          onClick={toggle}
        />
        <Wave takeId={selected.id} seed={selected.seed} onSeek={seek} />
        <span className="note tabular-nums">{clock(selected.seconds)}</span>
      </div>
      {canRead && (
        <div className="why">
          <button
            type="button"
            className="ghost"
            aria-expanded={reading}
            aria-controls={linesId}
            onClick={() => setReading((r) => !r)}
          >
            {copy.take.readAlong}
          </button>
        </div>
      )}
      {canRead && reading && (
        <Lines
          id={linesId}
          takeId={selected.id}
          lines={selected.lines}
          onSeek={(line) => playAt(line.start)}
        />
      )}
      {isListening(selected) && <p className="note">{copy.take.listening}</p>}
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
          onClick={() => mark(moment())}
        >
          {copy.take.markMoment}
        </button>
        <button
          type="button"
          className="ghost"
          disabled={!canRetake}
          title={copy.take.fromHereHint}
          onClick={() => send(copy.take.fromHereMessage, [moment()])}
        >
          {copy.take.fromHere}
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
