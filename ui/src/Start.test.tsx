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

// The Start also asks for the artists and the pinned references: none, unless a test says otherwise.
const EXTRAS: Routes = {
  "GET /api/artists": () => [],
  "GET /api/sheets?pinned=1": () => [],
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

const idea = () => screen.getByLabelText("What is it about?");

test("an empty library invites instead of reporting", async () => {
  start({ "GET /api/songs": () => [] });
  render(<App />);
  expect(screen.getByText("Getting your songs.")).toBeInTheDocument();
  expect(await screen.findByText("Your songs gather here")).toBeInTheDocument();
  expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  expect(screen.queryByRole("link", { name: /title/ })).not.toBeInTheDocument();
  expect(
    screen.getByRole("button", { name: "Artist open" }),
  ).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Start the song" })).toBeDisabled();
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
  const none = screen.getByRole("region", { name: "No artist" });
  expect(within(none).getByText("No title yet")).toBeInTheDocument();
  // The most recently touched artist comes first and is the one a new song is by.
  expect(
    screen.getAllByRole("heading", { level: 2 }).map((h) => h.textContent),
  ).toEqual(["Nachtzug", "Fräulein Föhn", "No artist"]);
  expect(
    screen.getByRole("button", { name: "Artist Nachtzug" }),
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
    await screen.findByRole("navigation", { name: "Where the song stands" }),
  ).toBeInTheDocument();
  expect(callsTo(calls, "POST", "/api/songs")[0].body).toEqual({
    text: "Ein Lied über den Föhn",
    artist: "Nachtzug",
  });
  expect(window.location.pathname).toBe("/songs/new");
  // Back leads to the Start again.
  window.history.back();
  expect(await screen.findByLabelText("What is it about?")).toBeVisible();
});

test("the artist picker: another artist, a new one, or nobody yet", async () => {
  const calls = start({
    "GET /api/songs": () => LIBRARY,
    "POST /api/songs": () => failure(),
  });
  vi.spyOn(console, "error").mockImplementation(() => {});
  render(<App />);
  await screen.findByRole("region", { name: "Nachtzug" });
  fireEvent.change(idea(), { target: { value: "Ein Lied" } });
  const send = screen.getByRole("button", { name: "Start the song" });
  const sent = () => callsTo(calls, "POST", "/api/songs").at(-1)?.body;

  fireEvent.click(screen.getByRole("button", { name: /^Artist / }));
  expect(screen.getByRole("button", { name: "Nachtzug" })).toHaveAttribute(
    "aria-pressed",
    "true",
  );
  fireEvent.click(screen.getByRole("button", { name: "Fräulein Föhn" }));
  expect(
    screen.getByRole("button", { name: "Artist Fräulein Föhn" }),
  ).toHaveAttribute("aria-expanded", "false");
  fireEvent.click(send);
  // The failure is one quiet line in the interface's own words, with a retry.
  expect(
    await screen.findByText("The song could not be started just now."),
  ).toBeInTheDocument();
  expect(screen.queryByText(/the server's own words/)).not.toBeInTheDocument();
  expect(sent()).toEqual({ text: "Ein Lied", artist: "Fräulein Föhn" });

  fireEvent.click(screen.getByRole("button", { name: /^Artist / }));
  const name = screen.getByLabelText("Name of a new artist");
  fireEvent.change(name, { target: { value: " Die Gleisarbeiter " } });
  fireEvent.keyDown(name, { key: "a" });
  fireEvent.keyDown(name, { key: "Enter" });
  expect(
    screen.getByRole("button", { name: "Artist Die Gleisarbeiter" }),
  ).toBeInTheDocument();
  fireEvent.click(screen.getByRole("button", { name: "Try again" }));
  await screen.findByText("The song could not be started just now.");
  expect(sent()).toEqual({ text: "Ein Lied", artist: "Die Gleisarbeiter" });

  fireEvent.click(screen.getByRole("button", { name: /^Artist / }));
  fireEvent.click(screen.getByRole("button", { name: "Leave open" }));
  fireEvent.click(send);
  await screen.findByText("The song could not be started just now.");
  expect(sent()).toEqual({ text: "Ein Lied", artist: "" });
  expect(callsTo(calls, "POST", "/api/songs")).toHaveLength(3);
});

const ideaButtons = () =>
  within(screen.getByRole("group", { name: "Ideas to tap" }))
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
  await screen.findByText("Your songs gather here");
  await waitFor(() =>
    expect(callsTo(calls, "GET", "/api/ideas")).toHaveLength(1),
  );
  expect(
    screen.queryByRole("group", { name: "Ideas to tap" }),
  ).not.toBeInTheDocument();
  expect(calls.filter((c) => c.path.startsWith("/api/ideas?"))).toEqual([]);
});

test("a library that does not load says so quietly and loads on retry", async () => {
  const routes = { ...EXTRAS, "GET /api/songs": (): unknown => failure() };
  serve(routes);
  vi.spyOn(console, "error").mockImplementation(() => {});
  render(<App />);
  expect(
    await screen.findByText("Your songs could not be loaded just now."),
  ).toBeInTheDocument();
  expect(screen.queryByText(/the server's own words/)).not.toBeInTheDocument();
  // The field works without the library.
  expect(idea()).toBeEnabled();
  routes["GET /api/songs"] = () => LIBRARY;
  fireEvent.click(screen.getByRole("button", { name: "Try again" }));
  expect(
    await screen.findByRole("region", { name: "Nachtzug" }),
  ).toBeInTheDocument();
  expect(
    screen.queryByText("Your songs could not be loaded just now."),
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
    await screen.findByRole("navigation", { name: "Where the song stands" }),
  ).toBeInTheDocument();
  expect(window.location.pathname).toBe("/songs/b");
  fireEvent.click(screen.getByRole("link", { name: "New song" }));
  expect(await screen.findByLabelText("What is it about?")).toBeVisible();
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
  ).toEqual(["Nachtzug", "No artist"]);
  expect(
    within(nachtzug).getByRole("link", { name: "Nachtzug" }),
  ).toHaveAttribute("href", "/artists/a1");
  expect(
    within(screen.getByRole("region", { name: "No artist" }))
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

test("the artist picker offers every artist, with songs or without, and the page takes the artist's colour", async () => {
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
  fireEvent.click(screen.getByRole("button", { name: /^Artist / }));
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
  fireEvent.click(screen.getByRole("button", { name: "Start the song" }));
  await screen.findByText("The song could not be started just now.");
  expect(callsTo(calls, "POST", "/api/songs")[0].body).toEqual({
    text: "Ein Lied",
    artist: "Die Gleisarbeiter",
  });
});

test("the address can ask for an artist: that one stands in the artist picker", async () => {
  start({ "GET /api/songs": () => LIBRARY });
  window.history.replaceState(null, "", "/?artist=Fr%C3%A4ulein%20F%C3%B6hn");
  render(<App />);
  await screen.findByRole("region", { name: "Nachtzug" });
  expect(
    screen.getByRole("button", { name: "Artist Fräulein Föhn" }),
  ).toBeInTheDocument();
});

test("pinned references wait under the field; a tap puts one into the sentence, another takes it out", async () => {
  start({
    "GET /api/songs": () => [],
    "GET /api/sheets?pinned=1": () => [
      sheet({ saved: true }),
      sheet({ id: "sh2", name: "Bossa am See", saved: true }),
    ],
  });
  render(<App />);
  const kept = await screen.findByRole("group", { name: "Pinned references" });
  expect(
    within(kept)
      .getAllByRole("button")
      .map((b) => b.textContent),
  ).toEqual(["Gleisarbeiter", "Bossa am See"]);
  fireEvent.change(idea(), { target: { value: "Ein Lied über den Föhn" } });
  const chip = within(kept).getByRole("button", { name: "Gleisarbeiter" });
  expect(chip).toHaveAttribute("aria-pressed", "false");
  fireEvent.click(chip);
  expect(idea()).toHaveValue(
    'Ein Lied über den Föhn in the style of "Gleisarbeiter"',
  );
  expect(idea()).toHaveFocus();
  expect(chip).toHaveAttribute("aria-pressed", "true");
  fireEvent.click(chip);
  expect(idea()).toHaveValue("Ein Lied über den Föhn");
  expect(chip).toHaveAttribute("aria-pressed", "false");
});

test("without pinned references, or when they do not load, the row is not there", async () => {
  start({
    "GET /api/songs": () => LIBRARY,
    "GET /api/artists": () => failure(),
    "GET /api/sheets?pinned=1": () => failure(),
  });
  vi.spyOn(console, "error").mockImplementation(() => {});
  render(<App />);
  await screen.findByRole("region", { name: "Nachtzug" });
  // Both reads have failed by the time the page says nothing about them.
  await waitFor(() => expect(console.error).toHaveBeenCalledTimes(2));
  expect(screen.queryByRole("group", { name: "Pinned references" })).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: /^Artist / }));
  expect(screen.getByRole("button", { name: "Fräulein Föhn" })).toBeVisible();
});
