import { useEffect, useRef, useState, type KeyboardEvent } from "react";
import type { Mark } from "../api";
import { copy } from "../copy";
import { TunePicker } from "../Tune";

// Where the user says what should happen: a sentence, the markers it is about, and up to three things to tap
// instead of typing.
export function Composer(props: {
  marks: Mark[];
  suggestions: string[];
  onUnmark(mark: Mark): void;
  onSend(text: string): void;
  // What was sent last is still being answered and nothing more is taken; what is typed meanwhile stays.
  busy?: boolean;
  // Takes a recording whose tune is to be followed; without it none can be picked.
  onTune?(file: File): void;
}) {
  const [text, setText] = useState("");
  const input = useRef<HTMLTextAreaElement>(null);

  const submit = () => {
    const said = text.trim();
    if (props.busy || (!said && props.marks.length === 0)) return;
    // A marker alone is a request too.
    props.onSend(said || copy.composer.markOnly);
    setText("");
    if (input.current) input.current.style.height = "";
  };

  // A marker is pointed at, then spoken about: the cursor goes where the sentence will be typed.
  const marked = props.marks.length;
  useEffect(() => {
    if (marked > 0) input.current?.focus();
  }, [marked]);

  const onKeyDown = (e: KeyboardEvent) => {
    if (e.key !== "Enter" || e.shiftKey || e.nativeEvent.isComposing) return;
    e.preventDefault();
    submit();
  };

  return (
    <>
      {props.suggestions.length > 0 && (
        <div
          className="says"
          role="group"
          aria-label={copy.composer.suggestions}
        >
          {props.suggestions.slice(0, 3).map((suggestion) => (
            <button
              key={suggestion}
              type="button"
              onClick={() => props.onSend(suggestion)}
            >
              {suggestion}
            </button>
          ))}
        </div>
      )}
      <div className="box">
        {props.marks.length > 0 && (
          <div className="marks">
            {props.marks.map((mark) => (
              <button
                key={mark.label}
                type="button"
                aria-label={copy.composer.unmark(mark.label)}
                onClick={() => props.onUnmark(mark)}
              >
                {mark.label}
              </button>
            ))}
          </div>
        )}
        <textarea
          ref={input}
          rows={1}
          placeholder={copy.composer.placeholder}
          aria-label={copy.composer.label}
          value={text}
          onChange={(e) => {
            setText(e.target.value);
            // Grows with what is typed, up to the stylesheet's limit.
            e.target.style.height = "auto";
            e.target.style.height = `${e.target.scrollHeight}px`;
          }}
          onKeyDown={onKeyDown}
        />
        {props.onTune && (
          <TunePicker
            className="pick"
            label={copy.tune.add}
            onFile={props.onTune}
          >
            ♪
          </TunePicker>
        )}
        <button
          type="button"
          className="send"
          aria-label={copy.composer.send}
          disabled={props.busy || (!text.trim() && props.marks.length === 0)}
          onClick={submit}
        >
          ↑
        </button>
      </div>
    </>
  );
}
