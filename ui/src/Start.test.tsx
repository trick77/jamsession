import {
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { expect, test, vi } from "vitest";
import App from "./App";
import { hueOf } from "./hue";
import { callsTo, failure, serve } from "./test/fakes";
import { song, thread } from "./test/fixtures";

const LIBRARY = [
  song({ id: "a", title: "Föhnsturm", artist: "Fräulein Föhn" }),
  song({ id: "b", title: "Gleis sieben", updatedAt: "2026-12-25T08:00:00Z" }),
  song({ id: "c", title: "Speisewagen", updatedAt: "2026-12-20T08:00:00Z" }),
  song({ id: "d", title: "", artist: "", updatedAt: "2026-11-01T08:00:00Z" }),
];

const idea = () => screen.getByLabelText("Worum soll es gehen?");

test("an empty library invites instead of reporting", async () => {
  serve({ "GET /api/songs": () => [] });
  render(<App />);
  expect(screen.getByText("Deine Songs werden geholt.")).toBeInTheDocument();
  expect(
    await screen.findByText("Hier sammeln sich deine Songs"),
  ).toBeInTheDocument();
  expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  expect(screen.queryByRole("link", { name: /Titel/ })).not.toBeInTheDocument();
  expect(
    screen.getByRole("button", { name: /von wem\? noch offen/ }),
  ).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Song beginnen" })).toBeDisabled();
});

test("the library shows the songs as tiles, grouped by artist", async () => {
  serve({ "GET /api/songs": () => LIBRARY });
  render(<App />);
  const nachtzug = await screen.findByRole("region", { name: "Nachtzug" });
  expect(
    within(nachtzug)
      .getAllByRole("link")
      .map((a) => a.getAttribute("href")),
  ).toEqual(["/songs/b", "/songs/c"]);
  const foehn = screen.getByRole("region", { name: "Fräulein Föhn" });
  expect(
    within(foehn).getByRole("link", { name: /Föhnsturm/ }),
  ).toBeInTheDocument();
  const none = screen.getByRole("region", { name: "Ohne Künstler" });
  expect(within(none).getByText("Noch ohne Titel")).toBeInTheDocument();
  // The most recently touched artist comes first and is the one a new song is by.
  expect(
    screen.getAllByRole("heading", { level: 2 }).map((h) => h.textContent),
  ).toEqual(["Nachtzug", "Fräulein Föhn", "Ohne Künstler"]);
  expect(
    screen.getByRole("button", { name: /von wem\? Nachtzug/ }),
  ).toBeInTheDocument();
  // A tile carries its own hue, the page the artist's.
  expect(
    screen
      .getByRole("link", { name: /Speisewagen/ })
      .style.getPropertyValue("--hue"),
  ).toBe(String(hueOf("c")));
  // The page is coloured in an effect, a moment after the tiles are there.
  await waitFor(() =>
    expect(document.documentElement.style.getPropertyValue("--hue")).toBe(
      String(hueOf("Nachtzug")),
    ),
  );
});

test("sending creates the song and goes to its page", async () => {
  const calls = serve({
    "GET /api/songs": () => LIBRARY,
    "POST /api/songs": () => song({ id: "new", title: "" }),
    "GET /api/songs/new": () =>
      thread({ song: song({ id: "new", title: "" }), recordings: [] }),
  });
  render(<App />);
  await screen.findByRole("region", { name: "Nachtzug" });
  fireEvent.change(idea(), { target: { value: "  Ein Lied über den Föhn  " } });
  fireEvent.keyDown(idea(), { key: "Enter", shiftKey: true });
  expect(callsTo(calls, "POST", "/api/songs")).toHaveLength(0);
  fireEvent.keyDown(idea(), { key: "Enter" });
  expect(
    await screen.findByRole("navigation", { name: "Stand des Songs" }),
  ).toBeInTheDocument();
  expect(callsTo(calls, "POST", "/api/songs")[0].body).toEqual({
    text: "Ein Lied über den Föhn",
    artist: "Nachtzug",
  });
  expect(window.location.pathname).toBe("/songs/new");
  // Back leads to the Start again.
  window.history.back();
  expect(await screen.findByLabelText("Worum soll es gehen?")).toBeVisible();
});

test("von wem: another artist, a new one, or nobody yet", async () => {
  const calls = serve({
    "GET /api/songs": () => LIBRARY,
    "POST /api/songs": () => failure(),
  });
  vi.spyOn(console, "error").mockImplementation(() => {});
  render(<App />);
  await screen.findByRole("region", { name: "Nachtzug" });
  fireEvent.change(idea(), { target: { value: "Ein Lied" } });
  const send = screen.getByRole("button", { name: "Song beginnen" });
  const sent = () => callsTo(calls, "POST", "/api/songs").at(-1)?.body;

  fireEvent.click(screen.getByRole("button", { name: /von wem/ }));
  expect(screen.getByRole("button", { name: "Nachtzug" })).toHaveAttribute(
    "aria-pressed",
    "true",
  );
  fireEvent.click(screen.getByRole("button", { name: "Fräulein Föhn" }));
  expect(
    screen.getByRole("button", { name: /von wem\? Fräulein Föhn/ }),
  ).toHaveAttribute("aria-expanded", "false");
  fireEvent.click(send);
  // The failure is one quiet line in the interface's own words, with a retry.
  expect(
    await screen.findByText("Der Song liess sich gerade nicht beginnen."),
  ).toBeInTheDocument();
  expect(screen.queryByText(/the server's own words/)).not.toBeInTheDocument();
  expect(sent()).toEqual({ text: "Ein Lied", artist: "Fräulein Föhn" });

  fireEvent.click(screen.getByRole("button", { name: /von wem/ }));
  const name = screen.getByLabelText("Name eines neuen Künstlers");
  fireEvent.change(name, { target: { value: " Die Gleisarbeiter " } });
  fireEvent.keyDown(name, { key: "a" });
  fireEvent.keyDown(name, { key: "Enter" });
  expect(
    screen.getByRole("button", { name: /von wem\? Die Gleisarbeiter/ }),
  ).toBeInTheDocument();
  fireEvent.click(screen.getByRole("button", { name: "Nochmal versuchen" }));
  await screen.findByText("Der Song liess sich gerade nicht beginnen.");
  expect(sent()).toEqual({ text: "Ein Lied", artist: "Die Gleisarbeiter" });

  fireEvent.click(screen.getByRole("button", { name: /von wem/ }));
  fireEvent.click(screen.getByRole("button", { name: "Noch offen" }));
  fireEvent.click(send);
  await screen.findByText("Der Song liess sich gerade nicht beginnen.");
  expect(sent()).toEqual({ text: "Ein Lied", artist: "" });
  expect(callsTo(calls, "POST", "/api/songs")).toHaveLength(3);
});

test("an example idea fills the field", async () => {
  serve({ "GET /api/songs": () => [] });
  render(<App />);
  await screen.findByText("Hier sammeln sich deine Songs");
  const ideas = within(
    screen.getByRole("group", { name: "Ideen zum Antippen" }),
  ).getAllByRole("button");
  expect(ideas).toHaveLength(3);
  fireEvent.click(ideas[1]);
  expect(idea()).toHaveValue("Ein Geburtstagslied für Oma Trudi");
  expect(idea()).toHaveFocus();
});

test("a library that does not load says so quietly and loads on retry", async () => {
  const routes = { "GET /api/songs": (): unknown => failure() };
  serve(routes);
  vi.spyOn(console, "error").mockImplementation(() => {});
  render(<App />);
  expect(
    await screen.findByText("Deine Songs liessen sich gerade nicht holen."),
  ).toBeInTheDocument();
  expect(screen.queryByText(/the server's own words/)).not.toBeInTheDocument();
  // The field works without the library.
  expect(idea()).toBeEnabled();
  routes["GET /api/songs"] = () => LIBRARY;
  fireEvent.click(screen.getByRole("button", { name: "Nochmal versuchen" }));
  expect(
    await screen.findByRole("region", { name: "Nachtzug" }),
  ).toBeInTheDocument();
  expect(
    screen.queryByText("Deine Songs liessen sich gerade nicht holen."),
  ).not.toBeInTheDocument();
});

test("a tile opens its song without leaving the page", async () => {
  serve({
    "GET /api/songs": () => LIBRARY,
    "GET /api/songs/b": () => thread({ song: song({ id: "b" }) }),
  });
  render(<App />);
  const tile = await screen.findByRole("link", { name: /Gleis sieben/ });
  // A modified click is the browser's: a new tab.
  fireEvent.click(tile, { metaKey: true });
  expect(window.location.pathname).toBe("/");
  fireEvent.click(tile);
  expect(
    await screen.findByRole("navigation", { name: "Stand des Songs" }),
  ).toBeInTheDocument();
  expect(window.location.pathname).toBe("/songs/b");
  fireEvent.click(screen.getByRole("link", { name: "Neuer Song" }));
  expect(await screen.findByLabelText("Worum soll es gehen?")).toBeVisible();
  expect(window.location.pathname).toBe("/");
});
