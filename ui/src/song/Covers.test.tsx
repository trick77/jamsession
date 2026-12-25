import {
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { expect, test } from "vitest";
import type { Thread } from "../api";
import App from "../App";
import { hueOf } from "../hue";
import { callsTo, serve } from "../test/fakes";
import {
  cover,
  item,
  recording,
  sheet,
  song,
  style,
  thread,
} from "../test/fixtures";

type Routes = Record<string, (body: unknown) => unknown>;

// Opens the song's page on a server that holds the given thread and takes what is said.
function open(held: Thread, more: Routes = {}) {
  const calls = serve({
    "GET /api/songs/s1": () => held,
    "GET /api/status": () => ({ worker: "busy", model: "m", waiting: 0 }),
    "POST /api/songs/s1/messages": () => undefined,
    ...more,
  });
  window.history.replaceState(null, "", "/songs/s1");
  render(<App />);
  return calls;
}

const said = (calls: ReturnType<typeof serve>) =>
  callsTo(calls, "POST", "/api/songs/s1/messages").map((c) => c.body);
const stand = () =>
  screen.findByRole("navigation", { name: "Stand des Songs" });

test("Cover: the picture, what it shows, Aktuell or Übernehmen, the machine's words under Details", async () => {
  const held = thread({
    song: song({ coverId: "c1" }),
    covers: [
      cover(),
      cover({ id: "c2", baseId: "c1", summary: "Derselbe Zug, dunkler." }),
    ],
    items: [item("cover", { ref: "c1" }), item("cover", { ref: "c2" })],
  });
  const calls = open(held, {
    "POST /api/songs/s1/use": (body) => {
      held.song = song(body as { coverId: string });
      return held.song;
    },
  });
  const [first, second] = await screen.findAllByRole("article", {
    name: "Cover",
  });
  expect(
    within(first).getByRole("img", {
      name: "Cover: Ein Zug fährt durch die Nacht.",
    }),
  ).toHaveAttribute("src", "/api/covers/c1/image");
  expect(
    within(first).getByText("Ein Zug fährt durch die Nacht."),
  ).toBeVisible();
  expect(within(first).getByText("Aktuell")).toBeInTheDocument();
  // Nothing is off: no warning, no hint.
  expect(within(first).queryByText(/Auf dem Bild steht/)).toBeNull();
  expect(within(first).queryByText(/Titel hat sich geändert/)).toBeNull();
  // The machine's words wait under Details.
  expect(screen.queryByText(/night train/)).toBeNull();
  fireEvent.click(within(first).getByRole("button", { name: "Details" }));
  expect(
    within(first).getByText(
      "a night train crossing a viaduct, deep blue, one warm light",
    ),
  ).toBeInTheDocument();
  expect(within(first).getByText("Gemalt von painter-1")).toBeInTheDocument();

  expect(
    within(second).getByRole("img", { name: "Cover: Derselbe Zug, dunkler." }),
  ).toHaveAttribute("src", "/api/covers/c2/image");
  fireEvent.click(within(second).getByRole("button", { name: "Übernehmen" }));
  expect(await within(second).findByText("Aktuell")).toBeInTheDocument();
  expect(
    within(first).getByRole("button", { name: "Übernehmen" }),
  ).toBeInTheDocument();
  expect(
    callsTo(calls, "POST", "/api/songs/s1/use").map((c) => c.body),
  ).toEqual([{ coverId: "c2" }]);
});

test("a cover in the making is a quiet square that can be stopped", async () => {
  const held = thread({
    covers: [
      cover({ status: "running", hasImage: false, read: "", hue: -1 }),
      cover({ id: "c2", status: "queued", hasImage: false, read: "", hue: -1 }),
    ],
    items: [item("cover", { ref: "c1" }), item("cover", { ref: "c2" })],
  });
  const calls = open(held, {
    "POST /api/songs/s1/cancel": () => {
      held.covers = held.covers.map((c) => ({ ...c, status: "cancelled" }));
      return undefined;
    },
  });
  const [running, queued] = await screen.findAllByRole("article", {
    name: "Cover",
  });
  expect(within(running).getByRole("status")).toHaveTextContent(
    "Das Cover entsteht",
  );
  expect(within(running).queryByRole("img")).toBeNull();
  expect(within(running).getByText("Läuft")).toBeInTheDocument();
  expect(within(queued).getByText("Wartet")).toBeInTheDocument();
  expect(
    within(running).getByText("Ein Zug fährt durch die Nacht."),
  ).toBeVisible();
  // Nothing to take over yet, and nothing to look up.
  expect(
    within(running).queryByRole("button", { name: "Übernehmen" }),
  ).toBeNull();
  expect(within(running).queryByRole("button", { name: "Details" })).toBeNull();
  // The Stand says it is on its way and leads to it.
  const part = within(await stand()).getByRole("button", { name: /Cover/ });
  expect(part).toHaveTextContent("Coverentsteht");
  fireEvent.click(part);
  expect(running).toHaveClass("flash");

  fireEvent.click(
    within(running).getByRole("button", { name: "Cover abbrechen" }),
  );
  // Stopped: one quiet line each, no card.
  await waitFor(() =>
    expect(screen.getAllByText("Dieses Cover wurde abgebrochen.")).toHaveLength(
      2,
    ),
  );
  expect(screen.queryByRole("article", { name: "Cover" })).toBeNull();
  expect(
    callsTo(calls, "POST", "/api/songs/s1/cancel").map((c) => c.body),
  ).toEqual([{ what: "cover" }]);
  expect(
    within(await stand()).getByRole("button", { name: /Cover/ }),
  ).toHaveTextContent("Covernoch offen");
});

test("a cover that failed is a plain sentence with one way on", async () => {
  const calls = open(
    thread({
      covers: [
        cover({ status: "failed", hasImage: false, read: "" }),
        // Marked done without a picture: nothing to show either.
        cover({ id: "c2", hasImage: false }),
      ],
      items: [item("cover", { ref: "c1" }), item("cover", { ref: "c2" })],
    }),
  );
  const [failed, empty] = await screen.findAllByRole("article", {
    name: "Cover",
  });
  expect(
    within(failed).getByText("Das Cover hat nicht geklappt."),
  ).toBeVisible();
  expect(
    within(empty).getByText("Das Cover hat nicht geklappt."),
  ).toBeVisible();
  expect(within(failed).queryByRole("img")).toBeNull();
  fireEvent.click(
    within(failed).getByRole("button", { name: "Nochmal versuchen" }),
  );
  await waitFor(() => expect(said(calls)).toHaveLength(1));
  expect(said(calls)[0]).toEqual({
    text: "Bitte das Cover nochmal versuchen.",
    marks: [],
  });
});

test("misspelt lettering is named, with the one way to correct it", async () => {
  const calls = open(
    thread({
      song: song({ coverId: "c1" }),
      covers: [
        cover({ read: "NACHTZUG NACH CHOR" }),
        // Spelt right, only set differently.
        cover({ id: "c2", read: "NACHTZUG\nNACH  CHUR" }),
        // Never looked at.
        cover({ id: "c3", read: "", hue: -1 }),
        // Looked at, and the writing is gone.
        cover({ id: "c4", read: "" }),
      ],
      items: [
        item("cover", { ref: "c1" }),
        item("cover", { ref: "c2" }),
        item("cover", { ref: "c3" }),
        item("cover", { ref: "c4" }),
      ],
    }),
  );
  const [wrong, right, unread, wiped] = await screen.findAllByRole("article", {
    name: "Cover",
  });
  expect(
    within(wiped).getByText(
      "Auf dem Bild fehlt die Schrift «Nachtzug nach Chur».",
    ),
  ).toBeVisible();
  expect(within(unread).queryByText(/Auf dem Bild fehlt/)).toBeNull();
  expect(
    within(wrong).getByText(
      "Auf dem Bild steht «NACHTZUG NACH CHOR» statt «Nachtzug nach Chur».",
    ),
  ).toBeVisible();
  expect(within(right).queryByText(/Auf dem Bild steht/)).toBeNull();
  expect(within(unread).queryByText(/Auf dem Bild steht/)).toBeNull();
  expect(
    within(right).queryByRole("button", { name: "Schrift korrigieren" }),
  ).toBeNull();
  fireEvent.click(
    within(wrong).getByRole("button", { name: "Schrift korrigieren" }),
  );
  await waitFor(() => expect(said(calls)).toHaveLength(1));
  expect(said(calls)[0]).toEqual({
    text: "Auf dem Cover steht «NACHTZUG NACH CHOR» statt «Nachtzug nach Chur». Bitte die Schrift korrigieren.",
    marks: [],
  });
});

test("a title that changed since shows on the current cover, which offers to follow", async () => {
  const calls = open(
    thread({
      song: song({ title: "Kurz nach elf", coverId: "c2" }),
      covers: [cover(), cover({ id: "c2" })],
      items: [item("cover", { ref: "c1" }), item("cover", { ref: "c2" })],
    }),
  );
  const [older, current] = await screen.findAllByRole("article", {
    name: "Cover",
  });
  expect(within(current).getByText("Titel hat sich geändert.")).toBeVisible();
  // An older cover is history: it says nothing about today's title.
  expect(within(older).queryByText(/Titel hat sich geändert/)).toBeNull();
  // The lettering itself is right, so there is nothing to correct.
  expect(within(current).queryByText(/Auf dem Bild steht/)).toBeNull();
  fireEvent.click(
    within(current).getByRole("button", { name: "Titel anpassen" }),
  );
  await waitFor(() => expect(said(calls)).toHaveLength(1));
  expect(said(calls)[0]).toEqual({
    text: "Der Titel heisst jetzt «Kurz nach elf». Bitte die Schrift auf dem Cover anpassen.",
    marks: [],
  });
});

test("a wish about a cover that does not count names it; an artist's line is no changed title", async () => {
  const calls = open(
    thread({
      song: song({ coverId: "c3" }),
      covers: [
        cover(),
        // No picture: the conversation does not count it.
        cover({ id: "c2", status: "failed", hasImage: false }),
        cover({
          id: "c3",
          lettering: "Nachtzug nach Chur\nDie Gleisarbeiter",
          read: "Nachtzug nach Chur Die Gleisarbeiter",
        }),
        cover({ id: "c4", read: "Nachtzug nach Chor" }),
      ],
      items: [
        item("cover", { ref: "c1" }),
        item("cover", { ref: "c3" }),
        item("cover", { ref: "c4" }),
      ],
    }),
  );
  const [, current, proposed] = await screen.findAllByRole("article", {
    name: "Cover",
  });
  expect(within(current).queryByText(/Titel hat sich geändert/)).toBeNull();
  fireEvent.click(
    within(proposed).getByRole("button", { name: "Schrift korrigieren" }),
  );
  await waitFor(() => expect(said(calls)).toHaveLength(1));
  expect(said(calls)[0]).toEqual({
    text: "Cover 3: Auf dem Cover steht «Nachtzug nach Chor» statt «Nachtzug nach Chur». Bitte die Schrift korrigieren.",
    marks: [],
  });
});

test("Ohne Schrift is offered only where the cover has lettering", async () => {
  const calls = open(
    thread({
      // No title yet: a lettered cover has nothing to differ from.
      song: song({ title: "", coverId: "c1" }),
      covers: [
        cover(),
        cover({ id: "c2", lettering: "", read: "", prompt: "", model: "" }),
      ],
      items: [item("cover", { ref: "c1" }), item("cover", { ref: "c2" })],
    }),
  );
  const [lettered, plain] = await screen.findAllByRole("article", {
    name: "Cover",
  });
  expect(
    within(plain).queryByRole("button", { name: "Ohne Schrift" }),
  ).toBeNull();
  expect(within(plain).queryByRole("button", { name: "Details" })).toBeNull();
  expect(within(lettered).queryByText(/Titel hat sich geändert/)).toBeNull();
  fireEvent.click(
    within(lettered).getByRole("button", { name: "Ohne Schrift" }),
  );
  await waitFor(() => expect(said(calls)).toHaveLength(1));
  expect(said(calls)[0]).toEqual({
    text: "Bitte das Cover ohne Schrift.",
    marks: [],
  });
});

test("the Stand leads with the chosen cover; picture and part jump to its card", async () => {
  open(
    thread({
      song: song({ coverId: "c1", hue: 200 }),
      covers: [
        cover(),
        cover({ id: "c2", status: "running", hasImage: false }),
      ],
      items: [item("cover", { ref: "c1" }), item("cover", { ref: "c2" })],
    }),
  );
  const nav = await stand();
  const buttons = within(nav).getAllByRole("button");
  expect(buttons.map((b) => b.textContent)).toEqual([
    "",
    "Nachtzug nach Chur",
    "TextFassung 1",
    "StilFassung 1",
    "Covergewählt",
    "Aufnahme1 von 3",
  ]);
  const thumb = within(nav).getByRole("button", { name: "Zum Cover" });
  expect(thumb).toBe(buttons[0]);
  expect(thumb.querySelector("img")).toHaveAttribute(
    "src",
    "/api/covers/c1/image",
  );
  // The chosen cover counts, not the one being painted after it.
  const [chosen] = screen.getAllByRole("article", { name: "Cover" });
  fireEvent.click(thumb);
  expect(chosen).toHaveClass("flash");
  fireEvent.click(within(nav).getByRole("button", { name: /^Cover/ }));
  expect(Element.prototype.scrollIntoView).toHaveBeenCalledTimes(2);
});

test("a chosen cover whose card the thread does not hold leads nowhere", async () => {
  open(thread({ song: song({ coverId: "gone" }) }));
  const nav = await stand();
  expect(within(nav).getByRole("button", { name: "Zum Cover" })).toBeDisabled();
  expect(within(nav).getByRole("button", { name: /^Cover/ })).toBeDisabled();
});

test("the page takes the hue the server names, and falls back where it names none", async () => {
  const held = thread({ song: song({ hue: 200 }) });
  const calls = serve({ "GET /api/songs/s1": () => held });
  window.history.replaceState(null, "", "/songs/s1");
  const { unmount } = render(<App />);
  await stand();
  await waitFor(() =>
    expect(document.documentElement.style.getPropertyValue("--hue")).toBe(
      "200",
    ),
  );
  unmount();
  held.song = song({ hue: -1 });
  render(<App />);
  await stand();
  await waitFor(() =>
    expect(document.documentElement.style.getPropertyValue("--hue")).toBe(
      String(hueOf("Nachtzug")),
    ),
  );
  expect(callsTo(calls, "GET", "/api/songs/s1").length).toBeGreaterThanOrEqual(
    2,
  );
});

test("the player bar shows the song's cover once it has one", async () => {
  open(
    thread({
      song: song({ coverId: "c1" }),
      covers: [cover()],
      items: [item("recording", { ref: "r1" })],
      recordings: [recording()],
    }),
  );
  const rec = await screen.findByRole("article", { name: "Aufnahme" });
  fireEvent.click(
    within(rec).getByRole("button", { name: "Aufnahme 1 abspielen" }),
  );
  const bar = await screen.findByRole("region", { name: "Was gerade läuft" });
  expect(bar.querySelector("img")).toHaveAttribute(
    "src",
    "/api/covers/c1/image",
  );
});

test("Stil-Vorlage: what was looked up, where, and one tap keeps it or lets it go", async () => {
  const held = thread({
    sheets: [
      sheet({
        sources: [
          { title: "Die Gleisarbeiter", url: "https://www.example.org/wiki/x" },
          { title: "", url: "https://musik.example.com/gleis" },
          { title: "Kein Link", url: "javascript:alert(1)" },
        ],
      }),
    ],
    items: [item("sheet", { ref: "sh1" })],
  });
  const calls = open(held, {
    "POST /api/sheets/sh1/save": (body) => {
      const { saved } = body as { saved: boolean };
      held.sheets = [{ ...held.sheets[0], saved }];
      return undefined;
    },
  });
  const card = await screen.findByRole("article", { name: "Stil-Vorlage" });
  expect(within(card).getByText("Gleisarbeiter")).toBeVisible();
  expect(
    within(card).getByText(
      "Rau und langsam, eine tiefe Stimme über einer Orgel.",
    ),
  ).toBeVisible();
  // The sources are plain links that open beside the song; what is no web address is no link.
  const links = within(card).getAllByRole("link");
  expect(
    links.map((a) => [
      a.textContent,
      a.getAttribute("href"),
      a.getAttribute("target"),
      a.getAttribute("rel"),
    ]),
  ).toEqual([
    [
      "Die Gleisarbeiterexample.org",
      "https://www.example.org/wiki/x",
      "_blank",
      "noopener",
    ],
    [
      "musik.example.com",
      "https://musik.example.com/gleis",
      "_blank",
      "noopener",
    ],
  ]);
  expect(within(card).getByText("Kein Link")).toBeVisible();
  // The writing model's words wait under Details.
  expect(screen.queryByText(/rough baritone/)).toBeNull();
  fireEvent.click(within(card).getByRole("button", { name: "Details" }));
  expect(
    within(card).getByText(
      "slow tempo, rough baritone, sustained organ, sparse drums",
    ),
  ).toBeInTheDocument();

  fireEvent.click(within(card).getByRole("button", { name: "Merken" }));
  const kept = await within(card).findByRole("button", { name: "Gemerkt" });
  expect(kept).toHaveAttribute("aria-pressed", "true");
  fireEvent.click(kept);
  expect(
    await within(card).findByRole("button", { name: "Merken" }),
  ).toHaveAttribute("aria-pressed", "false");
  expect(
    callsTo(calls, "POST", "/api/sheets/sh1/save").map((c) => c.body),
  ).toEqual([{ saved: true }, { saved: false }]);
});

test("a sheet without sources or traits shows neither; one the thread does not hold shows nothing", async () => {
  open(
    thread({
      sheets: [sheet({ sources: [], traits: "", saved: true })],
      items: [item("sheet", { ref: "sh1" }), item("sheet", { ref: "gone" })],
    }),
  );
  const cards = await screen.findAllByRole("article", { name: "Stil-Vorlage" });
  expect(cards).toHaveLength(1);
  expect(within(cards[0]).queryByRole("list")).toBeNull();
  expect(
    within(cards[0]).queryByRole("button", { name: "Details" }),
  ).toBeNull();
  expect(
    within(cards[0]).getByRole("button", { name: "Gemerkt" }),
  ).toBeInTheDocument();
});

test("a style written from a sheet names it", async () => {
  open(
    thread({
      styles: [
        style({ sheetId: "sh1" }),
        style({ id: "st2" }),
        // Written from a sheet this thread does not hold: the version alone.
        style({ id: "st3", sheetId: "gone" }),
      ],
      sheets: [sheet()],
      items: [
        item("style", { ref: "st1" }),
        item("style", { ref: "st2" }),
        item("style", { ref: "st3" }),
        item("cover", { ref: "gone" }),
      ],
    }),
  );
  const [first, second, third] = await screen.findAllByRole("article", {
    name: "Stil",
  });
  expect(
    within(first).getByText("Fassung 1, nach Vorlage: Gleisarbeiter"),
  ).toBeVisible();
  expect(within(second).getByText("Fassung 2")).toBeVisible();
  expect(within(third).getByText("Fassung 3")).toBeVisible();
  // A cover the thread does not hold shows nothing.
  expect(screen.queryByRole("article", { name: "Cover" })).toBeNull();
});
