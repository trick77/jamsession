import { vi } from "vitest";

// The server's event stream, driven by the test: emit("changed") is the server announcing a change.
export class FakeEventSource {
  static all: FakeEventSource[] = [];
  closed = false;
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
  }

  emit(type: string) {
    this.listeners.get(type)?.forEach((listener) => listener());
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

export type Call = { method: string; path: string; body: unknown };

// What a route answers: a value is sent as JSON, undefined is 204, a Response goes out as it is.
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
        typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
      calls.push({ method, path, body });
      const route = routes[`${method} ${path}`];
      if (!route) return failure(404);
      const answer = route(body);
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
