import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useState,
  type MouseEvent,
  type ReactNode,
} from "react";

export type Route =
  // artist: the name a new song is to go under, when the address asks for one.
  | { place: "start"; artist?: string }
  | { place: "song"; id: string }
  | { place: "artist"; id: string };

// Reads an address: the path, and for the Start its query.
export function parseRoute(address: string): Route {
  const [path, query = ""] = address.split("?", 2);
  const m = /^\/(songs|artists)\/([^/]+)\/?$/.exec(path);
  if (m) {
    return {
      place: m[1] === "songs" ? "song" : "artist",
      id: decodeURIComponent(m[2]),
    };
  }
  const artist = new URLSearchParams(query).get("artist");
  return artist ? { place: "start", artist } : { place: "start" };
}

export function songPath(id: string): string {
  return `/songs/${encodeURIComponent(id)}`;
}

export function artistPath(id: string): string {
  return `/artists/${encodeURIComponent(id)}`;
}

// The Start with the artist chosen under "Artist".
export function startPath(artist: string): string {
  return artist ? `/?artist=${encodeURIComponent(artist)}` : "/";
}

function address(): string {
  return window.location.pathname + window.location.search;
}

type Navigate = (path: string) => void;

export const NavigateContext = createContext<Navigate>(() => {});

export function useNavigate(): Navigate {
  return useContext(NavigateContext);
}

// The place the address names, and the way to another one. Back and forward arrive as popstate.
export function useRoute(): [Route, Navigate] {
  const [path, setPath] = useState(address);
  useEffect(() => {
    const onPop = () => setPath(address());
    window.addEventListener("popstate", onPop);
    return () => window.removeEventListener("popstate", onPop);
  }, []);
  const navigate = useCallback((to: string) => {
    if (to !== address()) window.history.pushState(null, "", to);
    setPath(to);
    window.scrollTo(0, 0);
  }, []);
  return [parseRoute(path), navigate];
}

// A real link (opens in a new tab like any other) that stays in the page on a plain click.
export function Link(props: {
  to: string;
  className?: string;
  children: ReactNode;
  style?: React.CSSProperties;
  title?: string;
}) {
  const navigate = useNavigate();
  const onClick = (e: MouseEvent) => {
    if (e.defaultPrevented || e.button !== 0) return;
    if (e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    e.preventDefault();
    navigate(props.to);
  };
  return (
    <a
      href={props.to}
      className={props.className}
      style={props.style}
      title={props.title}
      onClick={onClick}
    >
      {props.children}
    </a>
  );
}
