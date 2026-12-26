import { vi } from "vitest";

// The server's event stream, driven by the test: emit("changed") is the server announcing a change, emit("open")
// a connection that stands, emit("error") one the browser tries again by itself, drop() one it gave up on.
export class FakeEventSource {
  static readonly CONNECTING = 0;
  static readonly OPEN = 1;
  static readonly CLOSED = 2;
  static all: FakeEventSource[] = [];
  closed = false;
  readyState: number = FakeEventSource.CONNECTING;
  private listeners = new Map<string, Set<() => void>>();

  constructor(readonly url: string) {
    FakeEventSource.all.push(this);
  }

  addEventListener(type: string, listener: () => void) {
    const set = this.listeners.get(type) ?? new Set();
    set.add(listener);
    this.listeners.set(type, set);
  }

  close() {
    this.closed = true;
    this.readyState = FakeEventSource.CLOSED;
  }

  emit(type: string) {
    if (type === "open") this.readyState = FakeEventSource.OPEN;
    if (type === "error" && this.readyState === FakeEventSource.OPEN) {
      this.readyState = FakeEventSource.CONNECTING;
    }
    this.listeners.get(type)?.forEach((listener) => listener());
  }

  // The answer was not a stream (a proxy's 502): the browser closes it for good and says so once.
  drop() {
    this.readyState = FakeEventSource.CLOSED;
    this.emit("error");
  }
}

// An audio element that plays at once and tells so, as a browser would.
export class FakeAudio extends EventTarget {
  static all: FakeAudio[] = [];
  src = "";
  preload = "";
  currentTime = 0;
  duration = NaN;
  play = vi.fn(async () => {
    this.dispatchEvent(new Event("play"));
  });
  pause = vi.fn(() => {
    this.dispatchEvent(new Event("pause"));
  });

  constructor() {
    super();
    FakeAudio.all.push(this);
  }

  removeAttribute(name: string) {
    if (name === "src") this.src = "";
  }

  // Playback reaching a second, as the element would report it.
  reach(seconds: number) {
    this.currentTime = seconds;
    this.dispatchEvent(new Event("timeupdate"));
  }
}

// A file being dragged over the page or dropped on it, as the event's init.
export function dragged(...files: File[]) {
  return { dataTransfer: { types: ["Files"], files } };
}

export type Call = {
  method: string;
  path: string;
  // Parsed when it is JSON text; a file as it is.
  body: unknown;
  headers: Headers;
  signal?: AbortSignal;
};

// What a route answers: a value is sent as JSON, undefined is 204, a Response goes out as it is. A promise of
// one keeps the request open until the test settles it or the page gives the request up.
type Answer = (body: unknown) => unknown;

export function failure(status = 500): Response {
  return new Response(JSON.stringify({ error: "the server's own words" }), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

// Stubs fetch with routes keyed "METHOD /path". The object stays live: a test may swap a route between two calls.
// Returns the calls made, in order.
export function serve(routes: Record<string, Answer>): Call[] {
  const calls: Call[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const method = init?.method ?? "GET";
      const path = String(input);
      const body: unknown =
        typeof init?.body === "string"
          ? JSON.parse(init.body)
          : (init?.body ?? undefined);
      const signal = init?.signal ?? undefined;
      const headers = new Headers(init?.headers);
      calls.push({ method, path, body, headers, signal });
      const route = routes[`${method} ${path}`];
      if (!route) return failure(404);
      const answer = await Promise.race([
        route(body),
        new Promise<never>((_, reject) => {
          signal?.addEventListener("abort", () => reject(signal.reason));
        }),
      ]);
      if (answer instanceof Response) return answer;
      if (answer === undefined) return new Response(null, { status: 204 });
      return new Response(JSON.stringify(answer), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      });
    }),
  );
  return calls;
}

export function callsTo(calls: Call[], method: string, path: string): Call[] {
  return calls.filter((c) => c.method === method && c.path === path);
}
