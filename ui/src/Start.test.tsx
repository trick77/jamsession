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
import { artist, sheet, song, thread } from "./test/fixtures";

type Routes = Record<string, (body: unknown) => unknown>;

// The Start also asks for the artists and the saved styles: none, unless a test says otherwise.
const EXTRAS: Routes = {
  "GET /api/artists": () => [],
  "GET /api/sheets": () => [],
  "GET /api/ideas": () => ({ seq: 0, ideas: [], refreshing: false }),
};
const start = (routes: Routes) => serve({ ...EXTRAS, ...routes });

const LIBRARY = [
  song({
    id: "a",
    title: "Föhnsturm",
    artistId: "a2",
    artist: "Fräulein Föhn",
  }),
  song({ id: "b", title: "Gleis sieben", updatedAt: "2026-12-25T08:00:00Z" }),
  song({ id: "c", title: "Speisewagen", updatedAt: "2026-12-20T08:00:00Z" }),
  song({
    id: "d",
    title: "",
    artistId: "",
    artist: "",
    updatedAt: "2026-11-01T08:00:00Z",
  }),
];

const idea = () => screen.getByLabelText("Worum soll es gehen?");

test("an empty library invites instead of reporting", async () => {
  start({ "GET /api/songs": () => [] });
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
  start({ "GET /api/songs": () => LIBRARY });
  render(<App />);
  const nachtzug = await screen.findByRole("region", { name: "Nachtzug" });
  // The artist's name leads to the artist, the tiles to the songs.
  expect(
    within(nachtzug)
      .getAllByRole("link")
      .map((a) => a.getAttribute("href")),
  ).toEqual(["/artists/a1", "/songs/b", "/songs/c"]);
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
  const calls = start({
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
  const calls = start({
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

const ideaButtons = () =>
  within(screen.getByRole("group", { name: "Ideen zum Antippen" }))
    .getAllByRole("button")
    .map((b) => b.textContent);

test("an idea fills the field", async () => {
  start({
    "GET /api/songs": () => [],
    "GET /api/ideas": () => ({
      seq: 3,
      ideas: ["Der Hauswart räumt den Estrich", "Für Mara zum Schulanfang"],
      refreshing: false,
    }),
  });
  render(<App />);
  fireEvent.click(
    await screen.findByRole("button", { name: "Für Mara zum Schulanfang" }),
  );
  expect(idea()).toHaveValue("Für Mara zum Schulanfang");
  expect(idea()).toHaveFocus();
});

test("the ideas of last time stay until the new ones are written", async () => {
  let written = (_: unknown) => {};
  const calls = start({
    "GET /api/songs": () => [],
    "GET /api/ideas": () => ({ seq: 3, ideas: ["alt"], refreshing: true }),
    "GET /api/ideas?after=3": () =>
      new Promise((resolve) => {
        written = resolve;
      }),
  });
  render(<App />);
  await screen.findByRole("button", { name: "alt" });
  await waitFor(() =>
    expect(callsTo(calls, "GET", "/api/ideas?after=3")).toHaveLength(1),
  );
  expect(ideaButtons()).toEqual(["alt"]);
  written({ seq: 4, ideas: ["neu", "neuer"], refreshing: false });
  await screen.findByRole("button", { name: "neu" });
  expect(ideaButtons()).toEqual(["neu", "neuer"]);
  // Asked for once: the page does not keep waiting for ever newer ones.
  expect(callsTo(calls, "GET", "/api/ideas?after=3")).toHaveLength(1);
});

test("ideas missed while the page was away are read when it is back", async () => {
  vi.spyOn(console, "error").mockImplementation(() => {});
  const routes: Routes = {
    ...EXTRAS,
    "GET /api/songs": () => [],
    "GET /api/ideas": () => ({ seq: 0, ideas: [], refreshing: true }),
    // The wait is dropped, as on a phone that went to sleep.
    "GET /api/ideas?after=0": () => failure(502),
  };
  const calls = serve(routes);
  render(<App />);
  await waitFor(() =>
    expect(callsTo(calls, "GET", "/api/ideas?after=0")).toHaveLength(1),
  );
  await waitFor(() => expect(console.error).toHaveBeenCalled());
  routes["GET /api/ideas"] = () => ({
    seq: 1,
    ideas: ["neu"],
    refreshing: false,
  });
  document.dispatchEvent(new Event("visibilitychange"));
  await screen.findByRole("button", { name: "neu" });
  // Read once: coming back again with nothing missed asks for nothing.
  document.dispatchEvent(new Event("visibilitychange"));
  expect(callsTo(calls, "GET", "/api/ideas")).toHaveLength(2);
});

test("without ideas there is no empty row, and fresh ones are not waited for", async () => {
  const calls = start({ "GET /api/songs": () => [] });
  render(<App />);
  await screen.findByText("Hier sammeln sich deine Songs");
  await waitFor(() =>
    expect(callsTo(calls, "GET", "/api/ideas")).toHaveLength(1),
  );
  expect(
    screen.queryByRole("group", { name: "Ideen zum Antippen" }),
  ).not.toBeInTheDocument();
  expect(calls.filter((c) => c.path.startsWith("/api/ideas?"))).toEqual([]);
});

test("a library that does not load says so quietly and loads on retry", async () => {
  const routes = { ...EXTRAS, "GET /api/songs": (): unknown => failure() };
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
  start({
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

test("the library goes artist, album, song: albums in track order, loose songs first, nobody's last", async () => {
  const album = { albumId: "al1", album: "Letzte Verbindung" };
  start({
    "GET /api/songs": () => [
      song({
        id: "d",
        title: "",
        artistId: "",
        artist: "",
        updatedAt: "2026-12-30T08:00:00Z",
      }),
      song({ id: "b", title: "Gleis sieben", ...album, track: 2 }),
      song({
        id: "c",
        title: "Speisewagen",
        ...album,
        track: 1,
        coverId: "c9",
        hue: 40,
      }),
      song({ id: "e", title: "Kein Netz" }),
    ],
  });
  render(<App />);
  const nachtzug = await screen.findByRole("region", { name: "Nachtzug" });
  // Whoever has no artist comes last, however recently touched.
  expect(
    screen.getAllByRole("heading", { level: 2 }).map((h) => h.textContent),
  ).toEqual(["Nachtzug", "Ohne Künstler"]);
  expect(
    within(nachtzug).getByRole("link", { name: "Nachtzug" }),
  ).toHaveAttribute("href", "/artists/a1");
  expect(
    within(screen.getByRole("region", { name: "Ohne Künstler" }))
      .getAllByRole("link")
      .map((a) => a.getAttribute("href")),
  ).toEqual(["/songs/d"]);
  // The song on no album stands directly under the artist, the album below under its title.
  expect(
    within(nachtzug)
      .getAllByRole("link")
      .map((a) => a.getAttribute("href")),
  ).toEqual(["/artists/a1", "/songs/e", "/songs/c", "/songs/b"]);
  const shelf = within(nachtzug).getByRole("group", {
    name: "Letzte Verbindung",
  });
  expect(within(shelf).getByRole("heading", { level: 3 })).toHaveTextContent(
    "Letzte Verbindung",
  );
  expect(
    within(shelf)
      .getAllByRole("link")
      .map((a) => a.getAttribute("href")),
  ).toEqual(["/songs/c", "/songs/b"]);
  // A song with a cover shows its picture and takes its colour; one without, the drawn placeholder.
  const painted = within(shelf).getByRole("link", { name: /Speisewagen/ });
  expect(within(painted).getByRole("img")).toHaveAttribute(
    "src",
    "/api/covers/c9/image",
  );
  expect(painted.style.getPropertyValue("--hue")).toBe("40");
  const drawn = within(shelf).getByRole("link", { name: /Gleis sieben/ });
  expect(drawn.querySelector("svg")).not.toBeNull();
  expect(drawn.querySelector("img")).toBeNull();
  expect(drawn.style.getPropertyValue("--hue")).toBe(String(hueOf("b")));
});

test("the artist's name leads to the artist's page", async () => {
  start({
    "GET /api/songs": () => LIBRARY,
    "GET /api/artists/a2": () => ({
      artist: artist({ id: "a2", name: "Fräulein Föhn" }),
      albums: [],
      songs: [LIBRARY[0]],
    }),
  });
  render(<App />);
  fireEvent.click(await screen.findByRole("link", { name: "Fräulein Föhn" }));
  expect(
    await screen.findByRole("heading", { level: 1, name: "Fräulein Föhn" }),
  ).toBeInTheDocument();
  expect(window.location.pathname).toBe("/artists/a2");
});

test("von wem offers every artist, with songs or without, and the page takes the artist's colour", async () => {
  const calls = start({
    "GET /api/songs": () => LIBRARY,
    "GET /api/artists": () => [
      artist({ hue: 123 }),
      artist({ id: "a3", name: "Die Gleisarbeiter", hue: 300 }),
    ],
    "POST /api/songs": () => failure(),
  });
  vi.spyOn(console, "error").mockImplementation(() => {});
  render(<App />);
  await screen.findByRole("region", { name: "Nachtzug" });
  // The most recent artist stands, in the colour the server holds for them.
  await waitFor(() =>
    expect(document.documentElement.style.getPropertyValue("--hue")).toBe(
      "123",
    ),
  );
  fireEvent.click(screen.getByRole("button", { name: /von wem/ }));
  const chosen = await screen.findByRole("button", {
    name: "Die Gleisarbeiter",
  });
  fireEvent.click(chosen);
  await waitFor(() =>
    expect(document.documentElement.style.getPropertyValue("--hue")).toBe(
      "300",
    ),
  );
  fireEvent.change(idea(), { target: { value: "Ein Lied" } });
  fireEvent.click(screen.getByRole("button", { name: "Song beginnen" }));
  await screen.findByText("Der Song liess sich gerade nicht beginnen.");
  expect(callsTo(calls, "POST", "/api/songs")[0].body).toEqual({
    text: "Ein Lied",
    artist: "Die Gleisarbeiter",
  });
});

test("the address can ask for an artist: that one stands in von wem", async () => {
  start({ "GET /api/songs": () => LIBRARY });
  window.history.replaceState(null, "", "/?artist=Fr%C3%A4ulein%20F%C3%B6hn");
  render(<App />);
  await screen.findByRole("region", { name: "Nachtzug" });
  expect(
    screen.getByRole("button", { name: /von wem\? Fräulein Föhn/ }),
  ).toBeInTheDocument();
});

test("saved styles wait under the field; a tap puts one into the sentence, another takes it out", async () => {
  start({
    "GET /api/songs": () => [],
    "GET /api/sheets": () => [
      sheet({ saved: true }),
      sheet({ id: "sh2", name: "Bossa am See", saved: true }),
    ],
  });
  render(<App />);
  const kept = await screen.findByRole("group", { name: "Gemerkte Stile" });
  expect(
    within(kept)
      .getAllByRole("button")
      .map((b) => b.textContent),
  ).toEqual(["Gleisarbeiter", "Bossa am See"]);
  fireEvent.change(idea(), { target: { value: "Ein Lied über den Föhn" } });
  const chip = within(kept).getByRole("button", { name: "Gleisarbeiter" });
  expect(chip).toHaveAttribute("aria-pressed", "false");
  fireEvent.click(chip);
  expect(idea()).toHaveValue("Ein Lied über den Föhn im Stil «Gleisarbeiter»");
  expect(idea()).toHaveFocus();
  expect(chip).toHaveAttribute("aria-pressed", "true");
  fireEvent.click(chip);
  expect(idea()).toHaveValue("Ein Lied über den Föhn");
  expect(chip).toHaveAttribute("aria-pressed", "false");
});

test("without saved styles, or when they do not load, the row is not there", async () => {
  start({
    "GET /api/songs": () => LIBRARY,
    "GET /api/artists": () => failure(),
    "GET /api/sheets": () => failure(),
  });
  vi.spyOn(console, "error").mockImplementation(() => {});
  render(<App />);
  await screen.findByRole("region", { name: "Nachtzug" });
  // Both reads have failed by the time the page says nothing about them.
  await waitFor(() => expect(console.error).toHaveBeenCalledTimes(2));
  expect(screen.queryByRole("group", { name: "Gemerkte Stile" })).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: /von wem/ }));
  expect(screen.getByRole("button", { name: "Fräulein Föhn" })).toBeVisible();
});
