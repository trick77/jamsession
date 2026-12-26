import { useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { ApiError } from "./api";
import { audioType, MAX_TUNE_BYTES } from "./audio";
import { copy } from "./copy";

// Why a file cannot be a song's tune, in the interface's words; empty when it can.
export function refusalOf(file: File): string {
  if (!audioType(file)) return copy.tune.notAudio;
  if (file.size > MAX_TUNE_BYTES) return copy.tune.tooLarge;
  return "";
}

// What the server said against a file: why, in the interface's words (empty when it gave no reason of the file's),
// and whether sending the same one again is of any use.
export function refusedBy(err: unknown): { why: string; final: boolean } {
  switch (err instanceof ApiError ? err.status : 0) {
    case 415:
      return { why: copy.tune.notAudio, final: true };
    case 413:
      return { why: copy.tune.tooLarge, final: true };
    case 409:
      return { why: copy.tune.tooLate, final: false };
    case 400:
      return { why: copy.tune.brokeOff, final: false };
    default:
      return { why: "", final: false };
  }
}

const holdsFiles = (e: DragEvent) =>
  e.dataTransfer?.types.includes("Files") ?? false;

// The whole page takes a dropped file, and says so while one is dragged over it. Of several files the first that
// is audio counts.
export function DropTarget({ onFile }: { onFile(file: File): void }) {
  const [over, setOver] = useState(false);

  // Before the page is painted: a file dropped in between would be opened by the browser.
  useLayoutEffect(() => {
    const enter = (e: DragEvent) => {
      if (holdsFiles(e)) setOver(true);
    };
    // Without this the browser opens the file instead of dropping it.
    const allow = (e: DragEvent) => {
      if (holdsFiles(e)) e.preventDefault();
    };
    const drop = (e: DragEvent) => {
      if (!holdsFiles(e)) return;
      e.preventDefault();
      setOver(false);
      const files = [...(e.dataTransfer?.files ?? [])];
      const file = files.find((f) => audioType(f)) ?? files[0];
      if (file) onFile(file);
    };
    // No pointer moves during a drag: one that does means it ended out of sight.
    const ended = () => setOver(false);
    window.addEventListener("dragenter", enter);
    window.addEventListener("dragover", allow);
    window.addEventListener("drop", drop);
    window.addEventListener("pointermove", ended);
    return () => {
      window.removeEventListener("dragenter", enter);
      window.removeEventListener("dragover", allow);
      window.removeEventListener("drop", drop);
      window.removeEventListener("pointermove", ended);
    };
  }, [onFile]);

  if (!over) return null;
  // It covers the page and its content takes no pointer, so leaving it is leaving the window.
  return (
    <div className="drop" onDragLeave={() => setOver(false)}>
      <div>
        <i aria-hidden="true">♪</i>
        <b>{copy.tune.drop}</b>
        <p>{copy.tune.dropHint}</p>
      </div>
    </div>
  );
}

// Picks the file by hand, where nothing can be dragged.
export function TunePicker(props: {
  className: string;
  // For a button that shows only a sign.
  label?: string;
  disabled?: boolean;
  onFile(file: File): void;
  children: ReactNode;
}) {
  const input = useRef<HTMLInputElement>(null);
  return (
    <>
      <button
        type="button"
        className={props.className}
        aria-label={props.label}
        title={copy.tune.addHint}
        disabled={props.disabled}
        onClick={() => input.current?.click()}
      >
        {props.children}
      </button>
      <input
        ref={input}
        type="file"
        accept="audio/*"
        hidden
        onChange={(e) => {
          const file = e.target.files?.[0];
          // Emptied, so the same file can be picked again.
          e.target.value = "";
          if (file) props.onFile(file);
        }}
      />
    </>
  );
}
