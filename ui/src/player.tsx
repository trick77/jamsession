import { createContext, useContext, useSyncExternalStore } from "react";
import { audioUrl } from "./api";
import { copy } from "./copy";
import { clock } from "./format";
import { CoverArt } from "./Cover";
import { Link, songPath } from "./route";

// What plays: a take, and the words the bar shows for it.
export type Track = {
  takeId: string;
  songId: string;
  title: string;
  // The song's cover when the take was started; empty for none, the bar then draws the placeholder.
  coverId: string;
  // "Aufnahme 1".
  label: string;
  // The take's length as the server knows it, until the audio element knows better.
  seconds: number;
};

export type PlayerState = {
  track: Track | null;
  playing: boolean;
  time: number;
  duration: number;
};

export type Player = {
  subscribe(listener: () => void): () => void;
  get(): PlayerState;
  // Plays the track, or pauses it when it is the one playing.
  toggle(track: Track): void;
  // Plays the track from the given second.
  playAt(track: Track, seconds: number): void;
  pause(): void;
  // Forgets the track: the bar goes away.
  stop(): void;
};

// The one audio element of the app. It lives outside the places, so a take keeps playing while the user moves
// between them.
export function createPlayer(): Player {
  let audio: HTMLAudioElement | null = null;
  let state: PlayerState = {
    track: null,
    playing: false,
    time: 0,
    duration: 0,
  };
  const listeners = new Set<() => void>();
  const set = (patch: Partial<PlayerState>) => {
    state = { ...state, ...patch };
    listeners.forEach((l) => l());
  };

  const element = () => {
    if (audio) return audio;
    const el = new Audio();
    el.preload = "metadata";
    el.addEventListener("timeupdate", () => set({ time: el.currentTime }));
    el.addEventListener("durationchange", () => {
      if (Number.isFinite(el.duration) && el.duration > 0) {
        set({ duration: el.duration });
      }
    });
    el.addEventListener("play", () => set({ playing: true }));
    el.addEventListener("pause", () => set({ playing: false }));
    el.addEventListener("ended", () => set({ playing: false }));
    el.addEventListener("error", () => set({ playing: false }));
    audio = el;
    return el;
  };

  const load = (track: Track) => {
    const el = element();
    if (state.track?.takeId !== track.takeId) {
      el.src = audioUrl(track.takeId);
      set({ track, time: 0, duration: track.seconds });
    } else if (state.track.coverId !== track.coverId) {
      // The song got another cover since the take was started.
      set({ track });
    }
    return el;
  };

  const start = (el: HTMLAudioElement) => {
    set({ playing: true });
    // A refused or failed start (no file yet, autoplay rules) leaves the bar paused, without a message.
    void Promise.resolve(el.play()).catch(() => set({ playing: false }));
  };

  const pause = () => {
    audio?.pause();
    set({ playing: false });
  };

  return {
    subscribe(listener) {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
    get: () => state,
    toggle(track) {
      if (state.playing && state.track?.takeId === track.takeId) return pause();
      start(load(track));
    },
    playAt(track, seconds) {
      const el = load(track);
      el.currentTime = seconds;
      set({ time: seconds });
      start(el);
    },
    pause,
    stop() {
      if (audio) {
        audio.pause();
        audio.removeAttribute("src");
      }
      set({ track: null, playing: false, time: 0, duration: 0 });
    },
  };
}

export const PlayerContext = createContext<Player>(createPlayer());

export function usePlayer(): Player {
  return useContext(PlayerContext);
}

// A part of the player's state; the component renders again only when that part changes, so pick a primitive.
export function usePlayerState<T>(select: (state: PlayerState) => T): T {
  const player = usePlayer();
  return useSyncExternalStore(player.subscribe, () => select(player.get()));
}

// How far the given take is, 0 to 1, or -1 when it is not the one loaded.
export function useProgress(takeId: string): number {
  return usePlayerState((s) =>
    s.track?.takeId === takeId && s.duration > 0
      ? Math.min(1, s.time / s.duration)
      : -1,
  );
}

// What plays, at the bottom of every place.
export function PlayerBar() {
  const player = usePlayer();
  const track = usePlayerState((s) => s.track);
  const playing = usePlayerState((s) => s.playing);
  const time = usePlayerState((s) => Math.floor(s.time));
  const progress = useProgress(track?.takeId ?? "");
  if (!track) return null;
  return (
    <div className="now" role="region" aria-label={copy.player.region}>
      <span className="now-cover" aria-hidden="true">
        <CoverArt seed={track.songId} title="" coverId={track.coverId} />
      </span>
      <Link className="now-t" to={songPath(track.songId)}>
        {copy.player.playing(track.title, track.label)}
      </Link>
      <span className="now-bar">
        <i style={{ width: `${Math.max(0, progress) * 100}%` }} />
      </span>
      <span className="tabular-nums max-sm:hidden">{clock(time)}</span>
      <button
        type="button"
        className="playbtn mini"
        aria-pressed={playing}
        aria-label={playing ? copy.player.pause : copy.player.play}
        onClick={() => player.toggle(track)}
      />
    </div>
  );
}
