import { useId, useState, type ReactNode } from "react";
import { copy } from "../copy";

type Props = {
  id?: string;
  // What it is: "Text", "Stil", "Aufnahme".
  what: string;
  // Which one: "Fassung 2".
  sub?: string;
  // The sub line names a consequence the user should see.
  warn?: boolean;
  // One main action or a badge.
  main?: ReactNode;
  // At most two.
  secondary?: ReactNode;
  // Behind "Details": the only place for a musician's or a machine's words.
  details?: ReactNode;
  children: ReactNode;
};

// The one anatomy every card of a thread has.
export function Card(props: Props) {
  const [open, setOpen] = useState(false);
  const detailsId = useId();
  const foot = props.main || props.secondary || props.details;
  return (
    <article className="card" id={props.id} aria-label={props.what}>
      <div className="card-head">
        <b>{props.what}</b>
        {props.sub && (
          <span className={props.warn ? "warn" : undefined}>{props.sub}</span>
        )}
      </div>
      {props.children}
      {foot && (
        <div className="card-foot">
          {props.main}
          {props.secondary}
          {props.details && (
            <button
              type="button"
              className="more"
              aria-expanded={open}
              aria-controls={detailsId}
              onClick={() => setOpen((o) => !o)}
            >
              {copy.details.label}
            </button>
          )}
        </div>
      )}
      {open && props.details && (
        <div className="details" id={detailsId}>
          {props.details}
        </div>
      )}
    </article>
  );
}

export function MainAction(props: { onClick(): void; children: ReactNode }) {
  return (
    <button type="button" className="main" onClick={props.onClick}>
      {props.children}
    </button>
  );
}

export function Badge(props: { calm?: boolean; children: ReactNode }) {
  return (
    <span className={props.calm ? "badge calm" : "badge"}>
      {props.children}
    </span>
  );
}

// "Aktuell" when this version is the one that counts, else the action that makes it so.
export function Current(props: { current: boolean; onUse(): void }) {
  return props.current ? (
    <Badge>{copy.current}</Badge>
  ) : (
    <MainAction onClick={props.onUse}>{copy.use}</MainAction>
  );
}
