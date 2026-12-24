import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useState,
  type MouseEvent,
  type ReactNode,
} from "react";

export type Route = { place: "start" } | { place: "song"; id: string };

export function parseRoute(path: string): Route {
  const m = /^\/songs\/([^/]+)\/?$/.exec(path);
  return m
    ? { place: "song", id: decodeURIComponent(m[1]) }
    : { place: "start" };
}

export function songPath(id: string): string {
  return `/songs/${encodeURIComponent(id)}`;
}

type Navigate = (path: string) => void;

export const NavigateContext = createContext<Navigate>(() => {});

export function useNavigate(): Navigate {
  return useContext(NavigateContext);
}

// The place the address names, and the way to another one. Back and forward arrive as popstate.
export function useRoute(): [Route, Navigate] {
  const [path, setPath] = useState(() => window.location.pathname);
  useEffect(() => {
    const onPop = () => setPath(window.location.pathname);
    window.addEventListener("popstate", onPop);
    return () => window.removeEventListener("popstate", onPop);
  }, []);
  const navigate = useCallback((to: string) => {
    if (to !== window.location.pathname) window.history.pushState(null, "", to);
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
