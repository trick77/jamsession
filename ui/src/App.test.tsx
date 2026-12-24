import { fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import App from "./App";

type Answer = { status: number; body: unknown } | { text: string };

// Answers /api/songs with the queued answers in order, the last one for good.
function serve(...answers: Answer[]) {
  const calls: string[] = [];
  let n = 0;
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: RequestInfo | URL) => {
      calls.push(String(input));
      const a = answers[Math.min(n++, answers.length - 1)];
      if ("text" in a) return new Response(a.text, { status: 502 });
      return new Response(JSON.stringify(a.body), {
        status: a.status,
        headers: { "Content-Type": "application/json" },
      });
    }),
  );
  return calls;
}

afterEach(() => vi.unstubAllGlobals());

test("lists the songs the server holds", async () => {
  const calls = serve({
    status: 200,
    body: [
      {
        id: "a",
        title: "Nachtzug nach Chur",
        createdAt: "2026-12-24T20:00:00Z",
      },
      { id: "b", title: "Bergluft", createdAt: "2026-12-23T09:30:00Z" },
    ],
  });
  render(<App />);
  expect(screen.getByText("Loading songs")).toBeInTheDocument();
  expect(await screen.findByText("Nachtzug nach Chur")).toBeInTheDocument();
  expect(screen.getByText("Bergluft")).toBeInTheDocument();
  expect(screen.getAllByRole("listitem")).toHaveLength(2);
  expect(screen.queryByText("Loading songs")).not.toBeInTheDocument();
  expect(calls[0]).toBe("/api/songs");
});

test("says so when there are none", async () => {
  serve({ status: 200, body: [] });
  render(<App />);
  expect(await screen.findByText("No songs yet.")).toBeInTheDocument();
  expect(screen.queryByRole("list")).not.toBeInTheDocument();
});

test("shows the server's error and loads again on Try again", async () => {
  const calls = serve(
    { status: 500, body: { error: "could not read the songs" } },
    {
      status: 200,
      body: [{ id: "a", title: "Bergluft", createdAt: "2026-12-23T09:30:00Z" }],
    },
  );
  render(<App />);
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "could not read the songs",
  );
  fireEvent.click(screen.getByRole("button", { name: "Try again" }));
  expect(await screen.findByText("Bergluft")).toBeInTheDocument();
  expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  expect(calls.length).toBeGreaterThanOrEqual(2);
});

test("falls back to the status when the error is not JSON", async () => {
  serve({ text: "<html>Bad Gateway</html>" });
  render(<App />);
  expect(await screen.findByRole("alert")).toHaveTextContent("HTTP 502");
});
