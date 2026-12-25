import { useState } from "react";
import { ApiError, readUpSheet, saveSheet, type Item } from "../api";
import { copy } from "../copy";
import { cardId, hostOf } from "../model";
import { useSong } from "../song/context";
import { Card } from "./Card";

// A reference: how something the user named sounds. Written from what the model knows; whether that is good
// enough is the user's call, so the card says where it comes from and offers to search the web instead.
export function SheetCard({ item }: { item: Item }) {
  const { thread, act } = useSong();
  // The reference as it was when the search began: the search is over once the thread shows another, so the
  // button stays held until what was found is on the card.
  const [asked, setAsked] = useState<object | null>(null);
  const [problem, setProblem] = useState("");
  const sheet = thread.sheets.find((s) => s.id === item.ref);
  if (!sheet) return null;
  const sources = sheet.sources ?? [];
  const searched = sources.length > 0;
  const searching = asked === sheet;

  function search(id: string) {
    setAsked(sheet ?? null);
    setProblem("");
    readUpSheet(id).then(
      // The thread is read again: the card shows what the search made of the reference.
      () => act(() => Promise.resolve()),
      (err: unknown) => {
        console.error(err);
        setAsked(null);
        const status = err instanceof ApiError ? err.status : 0;
        if (status === 409) setProblem(copy.sheet.noSearch);
        else if (status === 422) setProblem(copy.sheet.nothingFound);
        else setProblem(copy.sheet.searchFailed);
      },
    );
  }

  const pin = (
    <button
      type="button"
      className={sheet.saved ? "badge" : sheet.known ? "main" : "ghost"}
      aria-pressed={sheet.saved}
      onClick={() => act(() => saveSheet(sheet.id, !sheet.saved))}
    >
      {sheet.saved ? copy.sheet.saved : copy.sheet.save}
    </button>
  );
  const web = (
    <button
      type="button"
      // A guess is best replaced: there the search is what the card proposes.
      className={sheet.known ? "ghost" : "main"}
      disabled={searching}
      onClick={() => search(sheet.id)}
    >
      {searching
        ? copy.sheet.searching
        : searched
          ? copy.sheet.searchAgain
          : copy.sheet.search}
    </button>
  );
  return (
    <Card
      id={cardId(item)}
      what={copy.sheet.what}
      sub={sheet.name}
      main={sheet.known ? pin : web}
      secondary={sheet.known ? web : pin}
      details={sheet.traits ? <p>{sheet.traits}</p> : undefined}
    >
      <p className="prose">{sheet.summary}</p>
      {searched ? (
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
      ) : (
        <p className="origin">
          {sheet.known ? copy.sheet.fromKnowledge : copy.sheet.guess}
        </p>
      )}
      {problem && (
        <p className="origin" role="status">
          {problem}
        </p>
      )}
    </Card>
  );
}
