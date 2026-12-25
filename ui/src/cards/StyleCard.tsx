import { use as takeOver, type Item } from "../api";
import { copy } from "../copy";
import { facts } from "../format";
import { cardId, versionOf } from "../model";
import { useSong } from "../song/context";
import { Card, Current } from "./Card";

// How the song sounds, as sentences; the numbers wait under "Details".
export function StyleCard({ item }: { item: Item }) {
  const { thread, act } = useSong();
  const style = thread.styles.find((s) => s.id === item.ref);
  if (!style) return null;
  const values = facts(style);
  const version = copy.version(versionOf(thread.styles, style.id));
  const sheet = style.sheetId
    ? thread.sheets.find((s) => s.id === style.sheetId)
    : undefined;
  return (
    <Card
      id={cardId(item)}
      what={copy.style.what}
      sub={sheet ? copy.style.fromSheet(version, sheet.name) : version}
      main={
        <Current
          current={thread.song.styleId === style.id}
          onUse={() =>
            act(() => takeOver(thread.song.id, { styleId: style.id }))
          }
        />
      }
      details={
        values || style.caption ? (
          <>
            {values && <p>{values}</p>}
            {style.caption && <p>{style.caption}</p>}
          </>
        ) : undefined
      }
    >
      <p className="prose">{style.summary}</p>
    </Card>
  );
}
