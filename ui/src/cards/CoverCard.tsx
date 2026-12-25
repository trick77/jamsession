import { cancel, coverImageUrl, use as takeOver, type Item } from "../api";
import { copy } from "../copy";
import { cardId, isMaking, misspelt, sameLettering } from "../model";
import { useSong } from "../song/context";
import { Badge, Card, Current, MainAction } from "./Card";

// One version of the song's picture: a quiet square while it is painted, then the picture, and what is off
// about its lettering with the one way to fix it.
export function CoverCard({ item }: { item: Item }) {
  const { thread, act, send } = useSong();
  const cover = thread.covers.find((c) => c.id === item.ref);
  if (!cover) return null;
  const song = thread.song;

  if (!cover.hasImage) {
    if (isMaking(cover)) {
      return (
        <Card
          id={cardId(item)}
          what={copy.cover.what}
          sub={cover.summary}
          main={
            <Badge calm>
              {cover.status === "running"
                ? copy.progress.runs
                : copy.progress.waits}
            </Badge>
          }
          secondary={
            <button
              type="button"
              className="ghost"
              aria-label={copy.cover.cancel}
              onClick={() => act(() => cancel(song.id, "cover"))}
            >
              {copy.cancel}
            </button>
          }
        >
          <div className="cov cov-wait" role="status">
            <span className="typing" aria-hidden="true">
              <i />
              <i />
              <i />
            </span>
            {copy.cover.making}
          </div>
        </Card>
      );
    }
    if (cover.status === "cancelled") {
      return (
        <p className="quiet" id={cardId(item)}>
          {copy.cover.cancelled}
        </p>
      );
    }
    return (
      <Card
        id={cardId(item)}
        what={copy.cover.what}
        main={
          <MainAction onClick={() => send(copy.cover.retryMessage)}>
            {copy.retry}
          </MainAction>
        }
      >
        <p className="prose">{copy.cover.failed}</p>
      </Card>
    );
  }

  const current = song.coverId === cover.id;
  const wrong = misspelt(cover);
  // The title moved on after the picture was lettered. Only the cover that counts says so: an older one is
  // history.
  const retitle =
    current &&
    cover.lettering !== "" &&
    song.title !== "" &&
    !sameLettering(song.title, cover.lettering);
  return (
    <Card
      id={cardId(item)}
      what={copy.cover.what}
      sub={cover.summary}
      main={
        <Current
          current={current}
          onUse={() => act(() => takeOver(song.id, { coverId: cover.id }))}
        />
      }
      secondary={
        cover.lettering ? (
          <button
            type="button"
            className="ghost"
            onClick={() => send(copy.cover.noLetteringMessage)}
          >
            {copy.cover.noLettering}
          </button>
        ) : undefined
      }
      details={
        cover.prompt || cover.model ? (
          <>
            {cover.prompt && <p>{cover.prompt}</p>}
            {cover.model && <p>{copy.cover.madeBy(cover.model)}</p>}
          </>
        ) : undefined
      }
    >
      <div className="cov-row">
        <img
          className="cov"
          src={coverImageUrl(cover.id)}
          alt={copy.cover.picture(cover.summary)}
        />
        {(wrong !== null || retitle) && (
          <div className="cov-notes">
            {wrong !== null && (
              <p className="quiet">
                <span>{copy.cover.misspelt(wrong, cover.lettering)}</span>
                <button
                  type="button"
                  className="ghost"
                  onClick={() =>
                    send(copy.cover.fixLetteringMessage(wrong, cover.lettering))
                  }
                >
                  {copy.cover.fixLettering}
                </button>
              </p>
            )}
            {retitle && (
              <p className="quiet">
                <span>{copy.cover.titleChanged}</span>
                <button
                  type="button"
                  className="ghost"
                  onClick={() => send(copy.cover.retitleMessage(song.title))}
                >
                  {copy.cover.retitle}
                </button>
              </p>
            )}
          </div>
        )}
      </div>
    </Card>
  );
}
