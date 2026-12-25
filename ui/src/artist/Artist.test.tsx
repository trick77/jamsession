import {
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { expect, test, vi } from "vitest";
import type { Artist, ArtistPage } from "../api";
import App from "../App";
import { hueOf } from "../hue";
import { callsTo, failure, serve } from "../test/fakes";
import { artist, song } from "../test/fixtures";

type Routes = Record<string, (body: unknown) => unknown>;

const ALBUMS = [
  { id: "al1", artistId: "a1", title: "Letzte Verbindung", createdAt: "" },
  { id: "al2", artistId: "a1", title: "Fensterplatz", createdAt: "" },
];

function page(over: Partial<ArtistPage> = {}): ArtistPage {
  return {
    artist: artist({ hue: 222 }),
    albums: ALBUMS,
    songs: [
      song({ id: "s1", albumId: "al1", album: "Letzte Verbindung", track: 2 }),
      song({
        id: "s2",
        title: "Gleis sieben",
        albumId: "al1",
        album: "Letzte Verbindung",
        track: 1,
      }),
      // The more recently touched album stands second, as the server lists it.
      song({
        id: "s3",
        title: "Kein Netz",
        albumId: "al2",
        album: "Fensterplatz",
        track: 1,
        updatedAt: "2026-12-30T08:00:00Z",
      }),
      song({ id: "s4", title: "Speisewagen" }),
    ],
    ...over,
  };
}

// Opens the artist's page on a server that holds the given page. The returned routes stay live.
function open(held: ArtistPage, more: Routes = {}) {
  const routes: Routes = { "GET /api/artists/a1": () => held, ...more };
  const calls = serve(routes);
  window.history.replaceState(null, "", "/artists/a1");
  render(<App />);
  return { calls, routes };
}

const name = () => screen.findByRole("heading", { level: 1 });
const message = () => screen.getByRole("textbox", { name: "Message" });
const changes = (calls: ReturnType<typeof serve>) =>
  callsTo(calls, "POST", "/api/artists/a1/change").map((c) => c.body);

function ask(text: string) {
  fireEvent.change(message(), { target: { value: text } });
  fireEvent.keyDown(message(), { key: "Enter" });
}

// A change the test answers when it chooses to.
function pending() {
  let answer: (value: Artist | Response) => void = () => {};
  const promise = new Promise<Artist | Response>((resolve) => {
    answer = resolve;
  });
  return { promise, answer: (value: Artist | Response) => answer(value) };
}

test("the artist's page: the name, the profile as four texts, the songs by album", async () => {
  open(page());
  expect(screen.getByText("Getting the artist.")).toBeInTheDocument();
  expect(await name()).toHaveTextContent("Nachtzug");
  const profile = screen.getByRole("region", { name: "Profile" });
  expect(
    within(profile)
      .getAllByRole("heading", { level: 2 })
      .map((h) => h.textContent),
  ).toEqual(["Sound", "Look", "Writing voice", "What has worked"]);
  expect(
    within(profile).getByText("Slow, warm songs in a minor key."),
  ).toBeVisible();
  expect(
    within(profile).getByText("Night blue and a single warm light."),
  ).toBeVisible();
  expect(
    within(profile).getByText(
      "Tells in the first person and in simple sentences.",
    ),
  ).toBeVisible();
  // An empty part invites instead of standing empty.
  expect(
    within(profile).getByText(
      "Still empty. What works in the songs gathers here.",
    ),
  ).toBeVisible();

  // The songs as on the Start: the loose one first, then the albums in the server's order, by track.
  const songs = screen.getByRole("region", { name: "Songs" });
  expect(
    within(songs)
      .getAllByRole("link")
      .map((a) => a.getAttribute("href")),
  ).toEqual(["/songs/s4", "/songs/s2", "/songs/s1", "/songs/s3"]);
  expect(
    within(songs)
      .getAllByRole("heading", { level: 3 })
      .map((h) => h.textContent),
  ).toEqual(["Letzte Verbindung", "Fensterplatz"]);
  // The page takes the artist's colour.
  await waitFor(() =>
    expect(document.documentElement.style.getPropertyValue("--hue")).toBe(
      "222",
    ),
  );
  expect(screen.getByRole("button", { name: "Send" })).toBeDisabled();
});

test("an artist with nothing yet: four invitations, no songs, a colour from the name", async () => {
  open(
    page({
      artist: artist({ sound: "", look: "", voice: "", proven: "" }),
      albums: [],
      songs: [],
    }),
  );
  await name();
  const profile = screen.getByRole("region", { name: "Profile" });
  expect(
    within(profile).getAllByText(/^(Nothing noted yet|Still empty)\. /),
  ).toHaveLength(4);
  expect(
    within(profile).getByText(
      "Nothing noted yet. Say below how the music should sound.",
    ),
  ).toBeVisible();
  expect(screen.getByText("No songs yet.")).toBeVisible();
  await waitFor(() =>
    expect(document.documentElement.style.getPropertyValue("--hue")).toBe(
      String(hueOf("Nachtzug")),
    ),
  );
});

test("saying what should change: busy until the answer, then the new profile with what changed marked", async () => {
  const held = page();
  const change = pending();
  const { calls } = open(held, {
    "POST /api/artists/a1/change": () => change.promise,
  });
  await name();
  ask("  Die Stimme etwas tiefer  ");
  // Until the answer is there the page says so and takes nothing more.
  expect(await screen.findByRole("status")).toHaveTextContent(
    "The profile is being rewritten",
  );
  expect(message()).toHaveValue("");
  fireEvent.change(message(), { target: { value: "Und mehr Klavier" } });
  expect(screen.getByRole("button", { name: "Send" })).toBeDisabled();
  fireEvent.keyDown(message(), { key: "Enter" });
  expect(changes(calls)).toEqual([{ text: "Die Stimme etwas tiefer" }]);
  // The old profile stands meanwhile.
  expect(screen.getByText("Slow, warm songs in a minor key.")).toBeVisible();

  change.answer(
    artist({
      hue: 30,
      sound: "Slow songs in a minor key, a deeper voice.",
      proven: "Deep voices carry the choruses.",
    }),
  );
  const sound = await screen.findByText(
    "Slow songs in a minor key, a deeper voice.",
  );
  expect(sound.parentElement).toHaveClass("chg");
  expect(
    screen.getByText("Deep voices carry the choruses.").parentElement,
  ).toHaveClass("chg");
  expect(
    screen.getByText("Night blue and a single warm light.").parentElement,
  ).not.toHaveClass("chg");
  expect(screen.queryByText("Slow, warm songs in a minor key.")).toBeNull();
  expect(screen.queryByRole("status")).toBeNull();
  // What was typed meanwhile is still there and can go out now.
  expect(message()).toHaveValue("Und mehr Klavier");
  expect(screen.getByRole("button", { name: "Send" })).toBeEnabled();
  // The colour follows the profile.
  await waitFor(() =>
    expect(document.documentElement.style.getPropertyValue("--hue")).toBe("30"),
  );
});

test("a new name shows as the page's title and goes along to a new song", async () => {
  const { calls } = open(page(), {
    "POST /api/artists/a1/change": () => artist({ name: "Nachtexpress" }),
    "GET /api/songs": () => [],
    "GET /api/artists": () => [],
    "GET /api/sheets?pinned=1": () => [],
  });
  await name();
  ask("Nenn dich Nachtexpress");
  expect(
    await screen.findByRole("heading", { level: 1, name: "Nachtexpress" }),
  ).toBeInTheDocument();
  expect(changes(calls)).toEqual([{ text: "Nenn dich Nachtexpress" }]);
  // Nothing of the profile changed, so nothing is marked.
  expect(document.querySelectorAll(".chg")).toHaveLength(0);

  fireEvent.click(screen.getByRole("link", { name: "New song" }));
  expect(await screen.findByLabelText("What is it about?")).toBeVisible();
  expect(
    screen.getByRole("button", { name: "Artist Nachtexpress" }),
  ).toBeInTheDocument();
  expect(window.location.pathname + window.location.search).toBe(
    "/?artist=Nachtexpress",
  );
});

test("a name another artist has is refused in plain words", async () => {
  vi.spyOn(console, "error").mockImplementation(() => {});
  const { calls, routes } = open(page(), {
    "POST /api/artists/a1/change": () => failure(409),
  });
  await name();
  ask("Nenn dich Fräulein Föhn");
  expect(
    await screen.findByText("Another artist already has this name."),
  ).toBeVisible();
  expect(screen.queryByText(/the server's own words/)).toBeNull();
  // Nothing to try again as it was: another name is asked for.
  expect(screen.queryByRole("button", { name: "Try again" })).toBeNull();
  expect(await name()).toHaveTextContent("Nachtzug");
  routes["POST /api/artists/a1/change"] = () => artist({ name: "Föhnzug" });
  ask("Dann Föhnzug");
  expect(
    await screen.findByRole("heading", { level: 1, name: "Föhnzug" }),
  ).toBeInTheDocument();
  expect(
    screen.queryByText("Another artist already has this name."),
  ).toBeNull();
  expect(changes(calls)).toHaveLength(2);
});

test("a change that does not arrive is one quiet line with a retry of the same words", async () => {
  vi.spyOn(console, "error").mockImplementation(() => {});
  const { calls, routes } = open(page(), {
    "POST /api/artists/a1/change": () => failure(),
  });
  await name();
  ask("Mehr Klavier");
  expect(
    await screen.findByText("That did not get through just now."),
  ).toBeVisible();
  expect(screen.queryByText(/the server's own words/)).toBeNull();
  routes["POST /api/artists/a1/change"] = () =>
    artist({ sound: "Now with piano." });
  fireEvent.click(screen.getByRole("button", { name: "Try again" }));
  expect(await screen.findByText("Now with piano.")).toBeVisible();
  expect(screen.queryByText("That did not get through just now.")).toBeNull();
  expect(changes(calls)).toEqual([
    { text: "Mehr Klavier" },
    { text: "Mehr Klavier" },
  ]);
});

test("an artist that does not load says so, with a retry and a way back", async () => {
  vi.spyOn(console, "error").mockImplementation(() => {});
  const { routes } = open(page(), {
    "GET /api/artists/a1": () => failure(404),
    "GET /api/songs": () => [],
    "GET /api/artists": () => [],
    "GET /api/sheets?pinned=1": () => [],
  });
  expect(
    await screen.findByText("This artist could not be loaded."),
  ).toBeVisible();
  // Nothing to say anything to.
  expect(screen.queryByRole("textbox", { name: "Message" })).toBeNull();
  expect(screen.queryByRole("link", { name: "New song" })).toBeNull();
  expect(screen.getByRole("link", { name: "Back to start" })).toHaveAttribute(
    "href",
    "/",
  );
  routes["GET /api/artists/a1"] = () => page();
  fireEvent.click(screen.getByRole("button", { name: "Try again" }));
  expect(await name()).toHaveTextContent("Nachtzug");
  expect(screen.queryByText("This artist could not be loaded.")).toBeNull();

  fireEvent.click(screen.getByRole("link", { name: "jamsession" }));
  expect(await screen.findByLabelText("What is it about?")).toBeVisible();
  expect(window.location.pathname).toBe("/");
});
