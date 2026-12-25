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
const message = () => screen.getByRole("textbox", { name: "Nachricht" });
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
  expect(screen.getByText("Der Künstler wird geholt.")).toBeInTheDocument();
  expect(await name()).toHaveTextContent("Nachtzug");
  const profile = screen.getByRole("region", { name: "Profil" });
  expect(
    within(profile)
      .getAllByRole("heading", { level: 2 })
      .map((h) => h.textContent),
  ).toEqual(["Klang", "Bildsprache", "Textstimme", "Bewährtes"]);
  expect(
    within(profile).getByText("Langsame, warme Lieder in Moll."),
  ).toBeVisible();
  expect(
    within(profile).getByText("Nachtblau und ein einzelnes warmes Licht."),
  ).toBeVisible();
  expect(
    within(profile).getByText(
      "Erzählt in der Ich-Form und in einfachen Sätzen.",
    ),
  ).toBeVisible();
  // An empty part invites instead of standing empty.
  expect(
    within(profile).getByText(
      "Noch leer. Hier sammelt sich, was sich bei den Songs bewährt.",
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
  expect(screen.getByRole("button", { name: "Senden" })).toBeDisabled();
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
  const profile = screen.getByRole("region", { name: "Profil" });
  expect(within(profile).getAllByText(/^Noch /)).toHaveLength(4);
  expect(
    within(profile).getByText(
      "Noch nichts notiert. Sag unten, wie die Musik klingen soll.",
    ),
  ).toBeVisible();
  expect(screen.getByText("Noch keine Songs.")).toBeVisible();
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
    "Das Profil wird umgeschrieben",
  );
  expect(message()).toHaveValue("");
  fireEvent.change(message(), { target: { value: "Und mehr Klavier" } });
  expect(screen.getByRole("button", { name: "Senden" })).toBeDisabled();
  fireEvent.keyDown(message(), { key: "Enter" });
  expect(changes(calls)).toEqual([{ text: "Die Stimme etwas tiefer" }]);
  // The old profile stands meanwhile.
  expect(screen.getByText("Langsame, warme Lieder in Moll.")).toBeVisible();

  change.answer(
    artist({
      hue: 30,
      sound: "Langsame Lieder in Moll, eine tiefere Stimme.",
      proven: "Tiefe Stimmen tragen die Refrains.",
    }),
  );
  const sound = await screen.findByText(
    "Langsame Lieder in Moll, eine tiefere Stimme.",
  );
  expect(sound.parentElement).toHaveClass("chg");
  expect(
    screen.getByText("Tiefe Stimmen tragen die Refrains.").parentElement,
  ).toHaveClass("chg");
  expect(
    screen.getByText("Nachtblau und ein einzelnes warmes Licht.").parentElement,
  ).not.toHaveClass("chg");
  expect(screen.queryByText("Langsame, warme Lieder in Moll.")).toBeNull();
  expect(screen.queryByRole("status")).toBeNull();
  // What was typed meanwhile is still there and can go out now.
  expect(message()).toHaveValue("Und mehr Klavier");
  expect(screen.getByRole("button", { name: "Senden" })).toBeEnabled();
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
    "GET /api/sheets": () => [],
  });
  await name();
  ask("Nenn dich Nachtexpress");
  expect(
    await screen.findByRole("heading", { level: 1, name: "Nachtexpress" }),
  ).toBeInTheDocument();
  expect(changes(calls)).toEqual([{ text: "Nenn dich Nachtexpress" }]);
  // Nothing of the profile changed, so nothing is marked.
  expect(document.querySelectorAll(".chg")).toHaveLength(0);

  fireEvent.click(screen.getByRole("link", { name: "Neuer Song" }));
  expect(await screen.findByLabelText("Worum soll es gehen?")).toBeVisible();
  expect(
    screen.getByRole("button", { name: /von wem\? Nachtexpress/ }),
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
    await screen.findByText("Diesen Namen trägt schon ein anderer Künstler."),
  ).toBeVisible();
  expect(screen.queryByText(/the server's own words/)).toBeNull();
  // Nothing to try again as it was: another name is asked for.
  expect(
    screen.queryByRole("button", { name: "Nochmal versuchen" }),
  ).toBeNull();
  expect(await name()).toHaveTextContent("Nachtzug");
  routes["POST /api/artists/a1/change"] = () => artist({ name: "Föhnzug" });
  ask("Dann Föhnzug");
  expect(
    await screen.findByRole("heading", { level: 1, name: "Föhnzug" }),
  ).toBeInTheDocument();
  expect(
    screen.queryByText("Diesen Namen trägt schon ein anderer Künstler."),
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
    await screen.findByText("Das ist gerade nicht angekommen."),
  ).toBeVisible();
  expect(screen.queryByText(/the server's own words/)).toBeNull();
  routes["POST /api/artists/a1/change"] = () =>
    artist({ sound: "Jetzt mit Klavier." });
  fireEvent.click(screen.getByRole("button", { name: "Nochmal versuchen" }));
  expect(await screen.findByText("Jetzt mit Klavier.")).toBeVisible();
  expect(screen.queryByText("Das ist gerade nicht angekommen.")).toBeNull();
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
    "GET /api/sheets": () => [],
  });
  expect(
    await screen.findByText("Dieser Künstler liess sich nicht holen."),
  ).toBeVisible();
  // Nothing to say anything to.
  expect(screen.queryByRole("textbox", { name: "Nachricht" })).toBeNull();
  expect(screen.queryByRole("link", { name: "Neuer Song" })).toBeNull();
  expect(screen.getByRole("link", { name: "Zum Start" })).toHaveAttribute(
    "href",
    "/",
  );
  routes["GET /api/artists/a1"] = () => page();
  fireEvent.click(screen.getByRole("button", { name: "Nochmal versuchen" }));
  expect(await name()).toHaveTextContent("Nachtzug");
  expect(
    screen.queryByText("Dieser Künstler liess sich nicht holen."),
  ).toBeNull();

  fireEvent.click(screen.getByRole("link", { name: "jamsession" }));
  expect(await screen.findByLabelText("Worum soll es gehen?")).toBeVisible();
  expect(window.location.pathname).toBe("/");
});
