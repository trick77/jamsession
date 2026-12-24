import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
} from "react";
import { getThread, watch, type Thread } from "../api";

function atBottom(): boolean {
  const page = document.documentElement;
  return window.innerHeight + window.scrollY >= page.scrollHeight - 80;
}

function toBottom() {
  window.scrollTo(0, document.documentElement.scrollHeight);
}

// A song's thread, read on arrival, after every change the server announces and whenever reload is called. The
// page ends up at the thread's end on arrival, and stays there when the user was there before a change.
export function useThread(songId: string): {
  thread: Thread | null;
  // The last read did not go through; an earlier thread stays shown.
  failed: boolean;
  reload(): void;
} {
  const [thread, setThread] = useState<Thread | null>(null);
  const [failed, setFailed] = useState(false);
  // Reads can overtake each other; only the latest one counts.
  const latest = useRef(0);
  const stick = useRef(true);

  const reload = useCallback(() => {
    const mine = ++latest.current;
    getThread(songId).then(
      (read) => {
        if (mine !== latest.current) return;
        stick.current = stick.current || atBottom();
        setThread(read);
        setFailed(false);
      },
      (err: unknown) => {
        if (mine !== latest.current) return;
        console.error(err);
        setFailed(true);
      },
    );
  }, [songId]);

  useEffect(() => {
    reload();
    return watch(songId, reload);
  }, [songId, reload]);

  useLayoutEffect(() => {
    if (!thread || !stick.current) return;
    stick.current = false;
    toBottom();
  }, [thread]);

  return { thread, failed, reload };
}

// What the user just sent belongs in view: go to the end now, the answer then keeps the page there.
export function scrollToEnd() {
  toBottom();
}
