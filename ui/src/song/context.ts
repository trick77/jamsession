import { createContext, useContext } from "react";
import type { Mark, Status, Thread } from "../api";

// What every card of a song's thread works with.
export type SongContextValue = {
  thread: Thread;
  // The worker's state while something is being recorded or listened to; null until known.
  status: Status | null;
  // Runs a request and reads the thread again; a failure shows as one quiet line with a retry.
  act(action: () => Promise<unknown>): void;
  // Says something in the song's conversation.
  send(text: string, marks?: Mark[]): void;
  // Puts a marker into the composer.
  mark(mark: Mark): void;
  // Has the song follow a recording's tune.
  follow(file: File): void;
};

export const SongContext = createContext<SongContextValue | null>(null);

export function useSong(): SongContextValue {
  const value = useContext(SongContext);
  if (!value) throw new Error("no song in context");
  return value;
}
