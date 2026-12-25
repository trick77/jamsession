import { use as takeOver, type Item } from "../api";
import { copy } from "../copy";
import { changedLines, countLines, lineLabel, parseLyrics } from "../lyrics";
import { cardId, versionOf } from "../model";
import { useSong } from "../song/context";
import { Card, Current } from "./Card";

// The lyrics by section. A line can be tapped: it becomes a marker in the composer.
export function LyricsCard({ item }: { item: Item }) {
  const { thread, act, mark } = useSong();
  const lyrics = thread.lyrics.find((l) => l.id === item.ref);
  if (!lyrics) return null;
  const sections = parseLyrics(lyrics.body);
  // What changed is told against the version this one was rewritten from, which need not be the one before it.
  const base = lyrics.baseId
    ? thread.lyrics.find((l) => l.id === lyrics.baseId)
    : undefined;
  const changed = base
    ? changedLines(base.body, lyrics.body)
    : new Set<number>();
  const version = versionOf(thread.lyrics, lyrics.id);
  const notes = sections.filter((s) => s.note);
  return (
    <Card
      id={cardId(item)}
      what={copy.lyrics.what}
      sub={
        base
          ? copy.lyrics.changed(version, changed.size)
          : copy.lyrics.first(version)
      }
      main={
        <Current
          current={thread.song.lyricsId === lyrics.id}
          onUse={() =>
            act(() => takeOver(thread.song.id, { lyricsId: lyrics.id }))
          }
        />
      }
      details={
        <>
          <p>
            {copy.lyrics.counts(
              sections.length,
              countLines(sections),
              copy.languages[lyrics.language] ?? lyrics.language,
            )}
          </p>
          {notes.map((s, i) => (
            <p key={i}>{copy.lyrics.note(s.name, s.note)}</p>
          ))}
        </>
      }
    >
      <div className="lyr-body">
        {sections.map((section, i) => (
          <div className="sec" key={i}>
            {section.name && <span className="tag">{section.name}</span>}
            {section.lines.map((line) => {
              const label = lineLabel(section, line);
              return (
                <button
                  key={line.n}
                  type="button"
                  className={changed.has(line.n) ? "ln chg" : "ln"}
                  title={copy.lyrics.markLine(label)}
                  onClick={() =>
                    mark({
                      kind: "line",
                      ref: lyrics.id,
                      line: line.n,
                      label,
                    })
                  }
                >
                  {line.text}
                </button>
              );
            })}
          </div>
        ))}
      </div>
    </Card>
  );
}
