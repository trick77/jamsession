import { useEffect, useMemo, useRef } from "react";
import type { Line } from "../api";
import { copy } from "../copy";
import { sectionLabel } from "../lyrics";
import { isTimed, lineAt } from "../model";
import { usePlayerState } from "../player";

type Group = { name: string; lines: Line[] };

// Lines that follow each other under the same heading, as one block with that heading.
export function bySection(lines: Line[]): Group[] {
  const groups: Group[] = [];
  let section: string | undefined;
  for (const line of lines) {
    if (line.section !== section) {
      section = line.section;
      groups.push({ name: sectionLabel(section), lines: [] });
    }
    groups[groups.length - 1].lines.push(line);
  }
  return groups;
}

// A take's text to read along: the line being sung stands out and stays in view, a tap on a line jumps there.
export function Lines(props: {
  id: string;
  takeId: string;
  lines: Line[];
  onSeek(line: Line): void;
}) {
  const { lines, takeId } = props;
  const groups = useMemo(() => bySection(lines), [lines]);
  const current = usePlayerState((s) =>
    s.track?.takeId === takeId ? (lineAt(lines, s.time)?.index ?? -1) : -1,
  );
  const block = useRef<HTMLDivElement>(null);

  // Only the block moves, never the page; the stylesheet makes the move smooth unless motion is unwanted.
  useEffect(() => {
    const box = block.current;
    const line = box?.querySelector<HTMLElement>("[aria-current]");
    if (!box || !line) return;
    box.scrollTop = line.offsetTop - (box.clientHeight - line.offsetHeight) / 2;
  }, [current]);

  return (
    <div
      className="sung"
      id={props.id}
      ref={block}
      role="group"
      aria-label={copy.take.lines}
    >
      {groups.map((group) => (
        <div className="sec" key={group.lines[0].index}>
          {group.name && <span className="tag">{group.name}</span>}
          {group.lines.map((line) =>
            isTimed(line) ? (
              <button
                key={line.index}
                type="button"
                className={line.backing ? "ln back" : "ln"}
                aria-current={line.index === current ? "true" : undefined}
                onClick={() => props.onSeek(line)}
              >
                {line.text}
              </button>
            ) : (
              <p
                key={line.index}
                className={line.backing ? "ln back off" : "ln off"}
              >
                {line.text}
                {line.state === "unsung" && <small>{copy.take.unsung}</small>}
              </p>
            ),
          )}
        </div>
      ))}
    </div>
  );
}
