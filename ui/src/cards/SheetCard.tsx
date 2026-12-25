import { saveSheet, type Item } from "../api";
import { copy } from "../copy";
import { cardId, hostOf } from "../model";
import { useSong } from "../song/context";
import { Card } from "./Card";

// How something the user named sounds, looked up and written down; kept for other songs with one tap.
export function SheetCard({ item }: { item: Item }) {
  const { thread, act } = useSong();
  const sheet = thread.sheets.find((s) => s.id === item.ref);
  if (!sheet) return null;
  const sources = sheet.sources ?? [];
  return (
    <Card
      id={cardId(item)}
      what={copy.sheet.what}
      sub={sheet.name}
      main={
        <button
          type="button"
          className={sheet.saved ? "badge" : "main"}
          aria-pressed={sheet.saved}
          onClick={() => act(() => saveSheet(sheet.id, !sheet.saved))}
        >
          {sheet.saved ? copy.sheet.saved : copy.sheet.save}
        </button>
      }
      details={sheet.traits ? <p>{sheet.traits}</p> : undefined}
    >
      <p className="prose">{sheet.summary}</p>
      {sources.length > 0 && (
        <ul className="sources" aria-label={copy.sheet.sources}>
          {sources.map((source, i) => {
            const host = hostOf(source.url);
            return (
              <li key={i}>
                {host === null ? (
                  source.title
                ) : (
                  <a href={source.url} target="_blank" rel="noopener">
                    {source.title || host}
                    {source.title && <span>{host}</span>}
                  </a>
                )}
              </li>
            );
          })}
        </ul>
      )}
    </Card>
  );
}
