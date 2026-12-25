import {
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { expect, test, vi } from "vitest";
import type { Thread } from "../api";
import App from "../App";
import { hueOf } from "../hue";
import {
  callsTo,
  failure,
  FakeAudio,
  FakeEventSource,
  serve,
} from "../test/fakes";
import {
  BODY_1,
  BODY_2,
  item,
  lyrics,
  recording,
  song,
  style,
  take,
  thread,
} from "../test/fixtures";

// Opens the song's page on a server that holds the given thread. The returned routes stay live.
function open(
  held: Thread,
  more: Record<string, (body: unknown) => unknown> = {},
) {
  const routes: Record<string, (body: unknown) => unknown> = {
    "GET /api/songs/s1": () => held,
    "GET /api/status": () => ({ worker: "busy", model: "m", waiting: 0 }),
    ...more,
  };
  const calls = serve(routes);
  window.history.replaceState(null, "", "/songs/s1");
  render(<App />);
  return { calls, routes };
}

const card = (name: string) => screen.findByRole("article", { name });
const message = () => screen.getByRole("textbox", { name: "Nachricht" });
const said = (calls: ReturnType<typeof serve>) =>
  callsTo(calls, "POST", "/api/songs/s1/messages").map((c) => c.body);

test("the thread shows what was said, in order, and the Stand what counts", async () => {
  open(
    thread({
      items: [
        item("user", {
          text: "Lieber ein See.",
          data: {
            marks: [
              { kind: "line", ref: "l1", line: 7, label: "Strophe 2, Zeile 3" },
            ],
          },
        }),
        item("assistant", { text: "Eine Zeile neu." }),
        item("lyrics", { ref: "l1" }),
        item("style", { ref: "st1" }),
        item("recording", { ref: "r1" }),
      ],
    }),
  );
  const stand = await screen.findByRole("navigation", {
    name: "Stand des Songs",
  });
  expect(
    within(stand)
      .getAllByRole("button")
      .map((b) => b.textContent),
  ).toEqual([
    "Nachtzug nach Chur",
    "TextFassung 1",
    "StilFassung 1",
    "Covernoch offen",
    "Aufnahme1 von 3",
  ]);
  expect(screen.getByText("Lieber ein See.")).toHaveTextContent(
    "Strophe 2, Zeile 3Lieber ein See.",
  );
  expect(screen.getByText("Eine Zeile neu.")).toBeInTheDocument();
  expect(
    screen.getAllByRole("article").map((a) => a.getAttribute("aria-label")),
  ).toEqual(["Text", "Stil", "Aufnahme"]);
  // The page takes the artist's hue and arrives at the end of the thread.
  await waitFor(() =>
    expect(document.documentElement.style.getPropertyValue("--hue")).toBe(
      String(hueOf("Nachtzug")),
    ),
  );
  await waitFor(() => expect(window.scrollTo).toHaveBeenCalled());
  // No names card, so the title leads nowhere; a part jumps to its card.
  expect(within(stand).getByText("Nachtzug nach Chur")).toBeDisabled();
  fireEvent.click(within(stand).getByRole("button", { name: /Stil/ }));
  expect(Element.prototype.scrollIntoView).toHaveBeenCalledTimes(1);
  expect(await card("Stil")).toHaveClass("flash");
});

test("names: the current title is marked, tapping another takes it", async () => {
  const held = thread({
    items: [
      item("names", {
        data: { what: "title", names: ["Nachtzug nach Chur", "Kurz nach elf"] },
      }),
    ],
  });
  const { calls } = open(held, {
    "POST /api/songs/s1/use": (body) => {
      held.song = song({ title: (body as { title: string }).title });
      return held.song;
    },
  });
  const names = await card("Namen");
  expect(within(names).getByText("Titel für den Song")).toBeInTheDocument();
  expect(within(names).getByText("Aktuell")).toBeInTheDocument();
  const other = within(names).getByRole("button", { name: "Kurz nach elf" });
  expect(other).toHaveAttribute("aria-pressed", "false");
  // Tapping the current one asks for nothing.
  fireEvent.click(
    within(names).getByRole("button", { name: "Nachtzug nach Chur" }),
  );
  fireEvent.click(other);
  await waitFor(() => expect(other).toHaveAttribute("aria-pressed", "true"));
  expect(
    callsTo(calls, "POST", "/api/songs/s1/use").map((c) => c.body),
  ).toEqual([{ title: "Kurz nach elf" }]);
  const stand = screen.getByRole("navigation", { name: "Stand des Songs" });
  expect(within(stand).getByText("Kurz nach elf")).toBeEnabled();
});

test("names for the album never rename the song: they go through the conversation", async () => {
  const { calls } = open(
    thread({
      song: song({ album: "Fensterplatz" }),
      items: [
        item("names", {
          data: { what: "album", names: ["Fensterplatz", "Nachtfahrten"] },
        }),
      ],
    }),
    { "POST /api/songs/s1/messages": () => undefined },
  );
  const names = await card("Namen");
  expect(within(names).getByText("Name für das Album")).toBeInTheDocument();
  expect(within(names).getByText("Aktuell")).toBeInTheDocument();
  fireEvent.click(within(names).getByRole("button", { name: "Nachtfahrten" }));
  await waitFor(() => expect(said(calls)).toHaveLength(1));
  expect(said(calls)[0]).toEqual({
    text: "Der Song gehört aufs Album «Nachtfahrten».",
    marks: [],
  });
  expect(callsTo(calls, "POST", "/api/songs/s1/use")).toHaveLength(0);
});

test("names for the artist are asked for in the conversation", async () => {
  const { calls } = open(
    thread({
      song: song({ artist: "" }),
      items: [
        item("names", {
          data: { what: "artist", names: ["Die Gleisarbeiter"] },
        }),
      ],
    }),
    { "POST /api/songs/s1/messages": () => undefined },
  );
  const names = await card("Namen");
  expect(within(names).getByText("Name für den Künstler")).toBeInTheDocument();
  expect(within(names).queryByText("Aktuell")).not.toBeInTheDocument();
  fireEvent.click(
    within(names).getByRole("button", { name: "Die Gleisarbeiter" }),
  );
  await waitFor(() => expect(said(calls)).toHaveLength(1));
  expect(said(calls)[0]).toEqual({
    text: "Der Künstler soll «Die Gleisarbeiter» heissen.",
    marks: [],
  });
  // Without an artist the page takes the song's own hue.
  await waitFor(() =>
    expect(document.documentElement.style.getPropertyValue("--hue")).toBe(
      String(hueOf("s1")),
    ),
  );
});

test("lyrics: sections in German, Aktuell or Übernehmen, the changed line stands out", async () => {
  const held = thread({
    lyrics: [
      lyrics("l1", BODY_1),
      lyrics("l2", BODY_2, "l1"),
      // Rewritten from the first version, not from the one made just before it.
      lyrics("l3", BODY_1.replace("Gleis sieben", "Gleis neun"), "l1"),
      // Rewritten from a version the thread does not hold.
      lyrics("l4", BODY_2, "gone"),
    ],
    items: [
      item("lyrics", { ref: "l1" }),
      item("lyrics", { ref: "l2" }),
      item("lyrics", { ref: "l3" }),
      item("lyrics", { ref: "l4" }),
    ],
  });
  const { calls } = open(held, {
    "POST /api/songs/s1/use": (body) => {
      held.song = song(body as { lyricsId: string });
      return held.song;
    },
  });
  const [first, second, third, fourth] = await screen.findAllByRole("article", {
    name: "Text",
  });
  // Against the version it names, one line is new; against the one before it, two would be.
  expect(within(third).getByText("Fassung 3, 1 Zeile neu")).toBeVisible();
  expect(third.querySelectorAll(".chg")).toHaveLength(1);
  expect(
    within(third).getByRole("button", { name: "Gleis neun, kurz nach elf" }),
  ).toHaveClass("chg");
  expect(within(fourth).getByText("Fassung 4, erster Entwurf")).toBeVisible();
  expect(fourth.querySelectorAll(".chg")).toHaveLength(0);
  expect(within(first).getByText("Fassung 1, erster Entwurf")).toBeVisible();
  expect(within(first).getByText("Aktuell")).toBeInTheDocument();
  expect(within(first).getByText("Strophe 1")).toBeInTheDocument();
  expect(within(first).getByText("Refrain")).toBeInTheDocument();
  expect(within(first).queryByText(/Verse|Chorus/)).not.toBeInTheDocument();
  // The arrangement note is for Details only.
  expect(within(first).queryByText(/soft guitar/)).not.toBeInTheDocument();
  fireEvent.click(within(first).getByRole("button", { name: "Details" }));
  expect(
    within(first).getByText("3 Abschnitte, 7 Zeilen, Deutsch"),
  ).toBeInTheDocument();
  expect(within(first).getByText("Strophe 1: soft guitar")).toBeInTheDocument();
  fireEvent.click(within(first).getByRole("button", { name: "Details" }));
  expect(within(first).queryByText(/soft guitar/)).not.toBeInTheDocument();

  expect(within(second).getByText("Fassung 2, 1 Zeile neu")).toBeVisible();
  expect(
    within(second).getByRole("button", {
      name: "Draussen liegt der See, schwarz und still",
    }),
  ).toHaveClass("chg");
  expect(within(second).getAllByRole("button", { name: /./ })).not.toHaveLength(
    0,
  );
  expect(second.querySelectorAll(".chg")).toHaveLength(1);
  expect(first.querySelectorAll(".chg")).toHaveLength(0);

  fireEvent.click(within(second).getByRole("button", { name: "Übernehmen" }));
  expect(await within(second).findByText("Aktuell")).toBeInTheDocument();
  expect(
    within(first).getByRole("button", { name: "Übernehmen" }),
  ).toBeInTheDocument();
  expect(callsTo(calls, "POST", "/api/songs/s1/use")[0].body).toEqual({
    lyricsId: "l2",
  });
});

test("a tapped line reaches the conversation as a marker with its line number", async () => {
  const { calls } = open(thread({ items: [item("lyrics", { ref: "l1" })] }), {
    "POST /api/songs/s1/messages": () => undefined,
  });
  const text = await card("Text");
  const send = screen.getByRole("button", { name: "Senden" });
  expect(send).toBeDisabled();
  fireEvent.click(
    within(text).getByRole("button", {
      name: "Draussen ziehen Dörfer ohne Namen",
    }),
  );
  fireEvent.click(
    within(text).getByRole("button", { name: "Nachtzug nach Chur" }),
  );
  // Tapping a line twice keeps one marker.
  fireEvent.click(
    within(text).getByRole("button", { name: "Nachtzug nach Chur" }),
  );
  expect(
    screen.getByRole("button", { name: "Strophe 2, Zeile 3 entfernen" }),
  ).toBeInTheDocument();
  await waitFor(() => expect(message()).toHaveFocus());
  fireEvent.click(
    screen.getByRole("button", { name: "Refrain, Zeile 1 entfernen" }),
  );
  expect(
    screen.queryByRole("button", { name: "Refrain, Zeile 1 entfernen" }),
  ).not.toBeInTheDocument();

  fireEvent.change(message(), { target: { value: "Lieber ein See.\n" } });
  fireEvent.keyDown(message(), { key: "Enter", shiftKey: true });
  expect(said(calls)).toHaveLength(0);
  fireEvent.keyDown(message(), { key: "Enter" });
  await waitFor(() => expect(said(calls)).toHaveLength(1));
  expect(said(calls)[0]).toEqual({
    text: "Lieber ein See.",
    marks: [{ kind: "line", ref: "l1", line: 7, label: "Strophe 2, Zeile 3" }],
  });
  expect(message()).toHaveValue("");
  expect(
    screen.queryByRole("button", { name: /Zeile 3 entfernen/ }),
  ).not.toBeInTheDocument();

  // A marker alone is a request too; at most three ride along.
  for (const line of [
    "Gleis sieben, kurz nach elf",
    "Der Kaffee kalt, die Stadt wird klein",
    "Nimm mich mit, so weit du fährst",
    "Ein Fremder summt ein altes Lied",
  ]) {
    fireEvent.click(within(text).getByRole("button", { name: line }));
  }
  fireEvent.click(send);
  await waitFor(() => expect(said(calls)).toHaveLength(2));
  expect(said(calls)[1]).toMatchObject({
    text: "Das hier bitte anders.",
    marks: [{ line: 2 }, { line: 4 }, { line: 5 }],
  });
});

test("style: sentences on the card, a musician's words under Details", async () => {
  const held = thread({
    song: song({ styleId: "st2" }),
    styles: [
      style(),
      style({
        id: "st2",
        summary: "Schneller, in Dur.",
        bpm: 0,
        keyscale: "",
        beats: 0,
        seconds: 0,
        caption: "",
      }),
    ],
    items: [item("style", { ref: "st1" }), item("style", { ref: "st2" })],
    recordings: [],
  });
  const { calls } = open(held, {
    "POST /api/songs/s1/use": (body) => {
      held.song = song(body as { styleId: string });
      return held.song;
    },
  });
  const [first, second] = await screen.findAllByRole("article", {
    name: "Stil",
  });
  expect(within(first).getByText("Eher langsam, in Moll.")).toBeVisible();
  expect(within(first).getByText("Fassung 1")).toBeInTheDocument();
  expect(screen.queryByText(/BPM/)).not.toBeInTheDocument();
  fireEvent.click(within(first).getByRole("button", { name: "Details" }));
  expect(
    within(first).getByText("84 BPM, a-Moll, 4/4, 3:00"),
  ).toBeInTheDocument();
  expect(
    within(first).getByText("slow folk ballad, close female vocal"),
  ).toBeInTheDocument();
  // Nothing to detail: no Details.
  expect(within(second).getByText("Aktuell")).toBeInTheDocument();
  expect(
    within(second).queryByRole("button", { name: "Details" }),
  ).not.toBeInTheDocument();
  fireEvent.click(within(first).getByRole("button", { name: "Übernehmen" }));
  expect(await within(first).findByText("Aktuell")).toBeInTheDocument();
  expect(callsTo(calls, "POST", "/api/songs/s1/use")[0].body).toEqual({
    styleId: "st1",
  });
});

test("Aufnahme: the first take, its reason, a rating in one tap, the others behind a tap", async () => {
  const held = thread({ items: [item("recording", { ref: "r1" })] });
  const { calls } = open(held, {
    "POST /api/takes/t1/rating": (body) => {
      held.recordings = [recording()];
      held.recordings[0].takes[0].rating = (body as { rating: number }).rating;
      return undefined;
    },
    "POST /api/songs/s1/use": (body) => {
      held.song = song(body as { takeId: string });
      return held.song;
    },
  });
  const rec = await card("Aufnahme");
  expect(within(rec).getByText("1 von 3")).toBeInTheDocument();
  expect(within(rec).getByText("3:12")).toBeInTheDocument();
  expect(within(rec).getByText("singt den ganzen Text")).toBeInTheDocument();
  expect(within(rec).getByText(/Die beste von 3/)).toBeInTheDocument();
  expect(within(rec).getByText("Aktuell")).toBeInTheDocument();
  expect(
    within(rec).getByRole("link", { name: "Herunterladen" }),
  ).toHaveAttribute("href", "/api/takes/t1/download");
  expect(screen.queryByText(/Seed/)).not.toBeInTheDocument();
  fireEvent.click(within(rec).getByRole("button", { name: "Details" }));
  expect(
    within(rec).getByText("3:12, Seed 48213, 84 BPM, a-Moll, 4/4"),
  ).toBeInTheDocument();

  const keep = within(rec).getByRole("button", { name: "Behalten" });
  fireEvent.click(keep);
  await waitFor(() => expect(keep).toHaveAttribute("aria-pressed", "true"));
  // The same tap again takes the rating back.
  fireEvent.click(keep);
  await waitFor(() => expect(keep).toHaveAttribute("aria-pressed", "false"));
  fireEvent.click(within(rec).getByRole("button", { name: "Weg" }));
  await waitFor(() =>
    expect(callsTo(calls, "POST", "/api/takes/t1/rating")).toHaveLength(3),
  );
  expect(
    callsTo(calls, "POST", "/api/takes/t1/rating").map((c) => c.body),
  ).toEqual([{ rating: 1 }, { rating: 0 }, { rating: -1 }]);

  expect(
    within(rec).queryByRole("button", { name: /Aufnahme 2/ }),
  ).not.toBeInTheDocument();
  fireEvent.click(
    within(rec).getByRole("button", { name: "2 weitere anhören" }),
  );
  fireEvent.click(within(rec).getByRole("button", { name: /Aufnahme 2/ }));
  expect(within(rec).getByText("2 von 3")).toBeInTheDocument();
  expect(within(rec).getByText("3:08")).toBeInTheDocument();
  expect(
    within(rec).getByRole("link", { name: "Herunterladen" }),
  ).toHaveAttribute("href", "/api/takes/t2/download");
  fireEvent.click(within(rec).getByRole("button", { name: "Übernehmen" }));
  expect(await within(rec).findByText("Aktuell")).toBeInTheDocument();
  expect(callsTo(calls, "POST", "/api/songs/s1/use")[0].body).toEqual({
    takeId: "t2",
  });
  const stand = screen.getByRole("navigation", { name: "Stand des Songs" });
  expect(within(stand).getByText("2 von 3")).toBeInTheDocument();
});

test("one player: play, the bar, a marked moment, comparing at the same place, and it survives the way to the Start", async () => {
  const { calls } = open(
    thread({ items: [item("recording", { ref: "r1" })] }),
    {
      "POST /api/songs/s1/messages": () => undefined,
      "GET /api/songs": () => [song()],
      "GET /api/artists": () => [],
      "GET /api/sheets": () => [],
    },
  );
  const rec = await card("Aufnahme");
  const moment = within(rec).getByRole("button", { name: "Stelle markieren" });
  expect(moment).toBeDisabled();
  expect(
    screen.queryByRole("region", { name: "Was gerade läuft" }),
  ).not.toBeInTheDocument();

  fireEvent.click(
    within(rec).getByRole("button", { name: "Aufnahme 1 abspielen" }),
  );
  const bar = await screen.findByRole("region", { name: "Was gerade läuft" });
  expect(bar).toHaveTextContent("Nachtzug nach Chur, Aufnahme 1");
  expect(FakeAudio.all).toHaveLength(1);
  const audio = FakeAudio.all[0];
  expect(audio.src).toBe("/api/takes/t1/audio");
  expect(audio.play).toHaveBeenCalledTimes(1);
  expect(within(bar).getByRole("button", { name: "Pause" })).toHaveAttribute(
    "aria-pressed",
    "true",
  );

  audio.reach(72);
  expect(await within(bar).findByText("1:12")).toBeInTheDocument();
  // 72 of 192 seconds: the bars before that place are coloured.
  expect(rec.querySelectorAll(".wave .p")).toHaveLength(21);
  fireEvent.click(moment);
  expect(
    screen.getByRole("button", { name: "Aufnahme 1, bei 1:12 entfernen" }),
  ).toBeInTheDocument();
  fireEvent.click(screen.getByRole("button", { name: "Senden" }));
  await waitFor(() => expect(said(calls)).toHaveLength(1));
  expect(said(calls)[0]).toEqual({
    text: "Das hier bitte anders.",
    marks: [
      { kind: "moment", ref: "t1", seconds: 72, label: "Aufnahme 1, bei 1:12" },
    ],
  });

  // Comparing switches takes at the same place in the song.
  fireEvent.click(
    within(rec).getByRole("button", { name: "2 weitere anhören" }),
  );
  fireEvent.click(within(rec).getByRole("button", { name: "Vergleichen" }));
  expect(within(rec).getByText(/Vergleichen ist an/)).toBeInTheDocument();
  fireEvent.click(within(rec).getByRole("button", { name: /Aufnahme 3/ }));
  expect(audio.src).toBe("/api/takes/t3/audio");
  expect(audio.currentTime).toBe(72);
  expect(bar).toHaveTextContent("Nachtzug nach Chur, Aufnahme 3");
  // Without comparing, a take that replaces the playing one starts over.
  fireEvent.click(within(rec).getByRole("button", { name: "Vergleichen" }));
  fireEvent.click(within(rec).getByRole("button", { name: /Aufnahme 2/ }));
  expect(audio.src).toBe("/api/takes/t2/audio");
  expect(audio.currentTime).toBe(0);

  // A tap on the wave jumps there (a keyboard tap: to the start) and the element's own length counts once known.
  audio.duration = 190;
  audio.dispatchEvent(new Event("durationchange"));
  audio.reach(95);
  await waitFor(() =>
    expect(rec.querySelectorAll(".wave .p")).toHaveLength(28),
  );
  fireEvent.click(
    within(rec).getByRole("button", { name: "Zu einer Stelle springen" }),
  );
  expect(audio.currentTime).toBe(0);

  // Pause from the card, play from the bar.
  fireEvent.click(within(rec).getByRole("button", { name: "Pause" }));
  expect(audio.pause).toHaveBeenCalledTimes(1);
  expect(
    await within(bar).findByRole("button", { name: "Abspielen" }),
  ).toBeInTheDocument();
  fireEvent.click(within(bar).getByRole("button", { name: "Abspielen" }));
  expect(
    await within(bar).findByRole("button", { name: "Pause" }),
  ).toBeInTheDocument();

  // The same element keeps playing at the Start; the bar leads back to the song.
  fireEvent.click(screen.getByRole("link", { name: "jamsession" }));
  expect(await screen.findByLabelText("Worum soll es gehen?")).toBeVisible();
  const still = screen.getByRole("region", { name: "Was gerade läuft" });
  expect(still).toHaveTextContent("Nachtzug nach Chur, Aufnahme 2");
  expect(FakeAudio.all).toHaveLength(1);
  // A sound that ends, or fails, leaves the bar paused.
  audio.dispatchEvent(new Event("ended"));
  expect(
    await within(still).findByRole("button", { name: "Abspielen" }),
  ).toBeInTheDocument();
  fireEvent.click(within(still).getByRole("link"));
  expect(await card("Aufnahme")).toBeInTheDocument();
});

test("an Aufnahme made from an older text says so and offers to record again", async () => {
  const held = thread({
    song: song({ lyricsId: "l2" }),
    items: [item("recording", { ref: "r1" })],
  });
  const { calls } = open(held, {
    "POST /api/songs/s1/messages": () => undefined,
  });
  const rec = await card("Aufnahme");
  expect(within(rec).getByText("passt nicht mehr zum Text")).toHaveClass(
    "warn",
  );
  expect(within(rec).queryByText("Aktuell")).not.toBeInTheDocument();
  expect(
    within(rec).queryByRole("button", { name: "Übernehmen" }),
  ).not.toBeInTheDocument();
  const stand = screen.getByRole("navigation", { name: "Stand des Songs" });
  expect(within(stand).getByText("passt nicht mehr")).toBeInTheDocument();
  fireEvent.click(within(rec).getByRole("button", { name: "Neu aufnehmen" }));
  await waitFor(() => expect(said(calls)).toHaveLength(1));
  expect(said(calls)[0]).toEqual({ text: "Bitte neu aufnehmen.", marks: [] });
});

test("an Aufnahme made in an older style says so; while the new one is made it waits", async () => {
  open(
    thread({
      song: song({ styleId: "st2" }),
      styles: [style(), style({ id: "st2" })],
      items: [
        item("recording", { ref: "r1" }),
        item("recording", { ref: "r2" }),
      ],
      recordings: [
        recording(),
        recording({
          id: "r2",
          styleId: "st2",
          status: "queued",
          takes: [take("t9", { status: "queued", hasAudio: false })],
        }),
      ],
    }),
  );
  const rec = await card("Aufnahme");
  expect(
    within(rec).getByText("passt nicht mehr zum Stil"),
  ).toBeInTheDocument();
  expect(within(rec).getByText("Wird neu aufgenommen")).toBeInTheDocument();
  expect(
    within(rec).queryByRole("button", { name: "Neu aufnehmen" }),
  ).not.toBeInTheDocument();
  const stand = screen.getByRole("navigation", { name: "Stand des Songs" });
  expect(within(stand).getByText("läuft")).toBeInTheDocument();
});

function running(): Thread {
  return thread({
    song: song({ takeId: "" }),
    items: [item("recording", { ref: "r1" })],
    recordings: [
      recording({
        status: "running",
        takes: [
          take("t1"),
          take("t2", {
            status: "running",
            stage: "music",
            fraction: 0.55,
            hasAudio: false,
          }),
          take("t3", { status: "queued", fraction: 0, hasAudio: false }),
        ],
      }),
    ],
  });
}

test("Fortschritt: the step in plain words, how far, which take, and a way out", async () => {
  const { calls } = open(running(), {
    "GET /api/status": () => ({ worker: "busy", model: "m", waiting: 2 }),
    "POST /api/songs/s1/cancel": () => undefined,
  });
  const progress = await card("Fortschritt");
  const steps = within(progress).getAllByRole("listitem");
  expect(steps.map((s) => s.textContent)).toEqual([
    "schreibt den Plan",
    "nimmt auf",
    "poliert",
  ]);
  expect(steps[0]).toHaveClass("done");
  expect(steps[1]).toHaveAttribute("aria-current", "step");
  expect(steps[2]).not.toHaveClass("done");
  expect(within(progress).getByRole("progressbar")).toHaveAttribute(
    "aria-valuenow",
    "55",
  );
  expect(
    within(progress).getByText(
      "Aufnahme 2 von 3. Du kannst solange weiterschreiben.",
    ),
  ).toBeInTheDocument();
  expect(within(progress).getByText("Läuft")).toBeInTheDocument();
  expect(screen.queryByRole("article", { name: "Aufnahme" })).toBeNull();
  await waitFor(() =>
    expect(callsTo(calls, "GET", "/api/status").length).toBeGreaterThanOrEqual(
      1,
    ),
  );
  fireEvent.click(within(progress).getByRole("button", { name: "Details" }));
  expect(
    // Two are open, one of them is this card's own.
    await within(progress).findByText(
      "Eine weitere Aufnahme wartet in der Schlange.",
    ),
  ).toBeInTheDocument();
  fireEvent.click(within(progress).getByRole("button", { name: "Abbrechen" }));
  await waitFor(() =>
    expect(callsTo(calls, "POST", "/api/songs/s1/cancel")).toHaveLength(1),
  );
  // The recording is stopped, not an answer.
  expect(callsTo(calls, "POST", "/api/songs/s1/cancel")[0].body).toEqual({
    what: "recording",
  });
});

test("Fortschritt says when the Mac sleeps, and when it is starting up", async () => {
  const held = running();
  const { routes } = open(held, {
    "GET /api/status": () => ({ worker: "away", model: "", waiting: 0 }),
  });
  const progress = await card("Fortschritt");
  expect(
    await within(progress).findByText(
      /Der Mac schläft, es geht weiter, sobald er wach ist\./,
    ),
  ).toBeInTheDocument();
  expect(within(progress).getByText("Wartet")).toBeInTheDocument();
  expect(within(progress).getByRole("progressbar")).toHaveClass("wait");

  // The next change of the thread asks for the worker's state again.
  routes["GET /api/status"] = () => ({
    worker: "loading",
    model: "",
    waiting: 0,
  });
  routes["GET /api/songs/s1"] = () => ({ ...held });
  FakeEventSource.all[0].emit("changed");
  expect(
    await within(progress).findByText(
      "Der Mac macht sich bereit, gleich nimmt er auf.",
    ),
  ).toBeInTheDocument();
});

test("a recording that waits for its turn shows no step yet", async () => {
  vi.spyOn(console, "error").mockImplementation(() => {});
  open(
    thread({
      items: [item("recording", { ref: "r1" })],
      recordings: [
        recording({
          status: "queued",
          takes: [
            take("t1", { status: "queued", fraction: 0, hasAudio: false }),
          ],
        }),
      ],
    }),
    // The worker's state is not to be had: the card does without.
    { "GET /api/status": () => failure() },
  );
  const progress = await card("Fortschritt");
  expect(within(progress).getByText(/Gleich geht es los/)).toBeInTheDocument();
  expect(within(progress).getByText("Wartet")).toBeInTheDocument();
  expect(progress.querySelectorAll(".done, .now-step")).toHaveLength(0);
  expect(within(progress).getByRole("progressbar")).toHaveAttribute(
    "aria-valuenow",
    "0",
  );
  fireEvent.click(within(progress).getByRole("button", { name: "Details" }));
  expect(
    within(progress).getByText("Eine Aufnahme wird gemacht."),
  ).toBeInTheDocument();
});

test("a failed recording is a plain sentence with one way on, a cancelled one a quiet line", async () => {
  const { calls } = open(
    thread({
      items: [
        item("recording", { ref: "r1" }),
        item("recording", { ref: "r2" }),
        item("recording", { ref: "r3" }),
        item("recording", { ref: "gone" }),
        item("lyrics", { ref: "gone" }),
        item("style", { ref: "gone" }),
      ],
      recordings: [
        recording({ status: "failed", takes: [] }),
        recording({ id: "r2", status: "cancelled", takes: [] }),
        // Done, but nothing to hear: the same as failed.
        recording({
          id: "r3",
          takes: [take("t7", { status: "failed", hasAudio: false })],
        }),
      ],
    }),
    { "POST /api/songs/s1/messages": () => undefined },
  );
  const failed = await screen.findAllByRole("article", { name: "Aufnahme" });
  expect(failed).toHaveLength(2);
  expect(
    within(failed[0]).getByText("Die Aufnahme hat nicht geklappt."),
  ).toBeInTheDocument();
  expect(
    screen.getByText("Diese Aufnahme wurde abgebrochen."),
  ).toBeInTheDocument();
  // Rows the thread does not hold are left out, not broken.
  expect(screen.getAllByRole("article")).toHaveLength(2);
  fireEvent.click(
    within(failed[0]).getByRole("button", { name: "Nochmal versuchen" }),
  );
  await waitFor(() => expect(said(calls)).toHaveLength(1));
  expect(said(calls)[0]).toEqual({
    text: "Bitte nochmal aufnehmen.",
    marks: [],
  });
});

test("a recording that was stopped keeps what can already be heard", async () => {
  open(
    thread({
      song: song({ takeId: "" }),
      items: [
        item("recording", { ref: "r1" }),
        item("recording", { ref: "r2" }),
      ],
      recordings: [
        // Stopped takes may still say they wait or run: the recording's state and the audio count.
        recording({
          status: "cancelled",
          takes: [
            take("t1", { reason: "singt den ganzen Text" }),
            take("t2", { status: "running", stage: "music", hasAudio: false }),
            take("t3", { status: "queued", hasAudio: false }),
          ],
        }),
        recording({
          id: "r2",
          status: "failed",
          takes: [
            take("t4", { status: "failed", hasAudio: false }),
            take("t5", { status: "running", seconds: 188 }),
          ],
        }),
      ],
    }),
  );
  const [cancelled, failed] = await screen.findAllByRole("article", {
    name: "Aufnahme",
  });
  expect(screen.queryByRole("article", { name: "Fortschritt" })).toBeNull();
  expect(screen.queryByText("Diese Aufnahme wurde abgebrochen.")).toBeNull();
  expect(screen.queryByText("Die Aufnahme hat nicht geklappt.")).toBeNull();

  expect(within(cancelled).getByText("1 von 3")).toBeInTheDocument();
  expect(
    within(cancelled).getByText("singt den ganzen Text"),
  ).toBeInTheDocument();
  expect(
    within(cancelled).getByText("Der Rest wurde abgebrochen."),
  ).toBeInTheDocument();
  expect(
    within(cancelled).getByRole("button", { name: "Aufnahme 1 abspielen" }),
  ).toBeInTheDocument();
  expect(
    within(cancelled).getByRole("link", { name: "Herunterladen" }),
  ).toHaveAttribute("href", "/api/takes/t1/download");
  expect(
    within(cancelled).getByRole("button", { name: "Übernehmen" }),
  ).toBeInTheDocument();
  // One take to hear: nothing behind a further tap.
  expect(
    within(cancelled).queryByRole("button", { name: /weitere anhören/ }),
  ).toBeNull();

  expect(within(failed).getByText("2 von 2")).toBeInTheDocument();
  expect(
    within(failed).getByText("Der Rest hat nicht geklappt."),
  ).toBeInTheDocument();
  expect(
    within(failed).getByRole("button", { name: "Aufnahme 2 abspielen" }),
  ).toBeInTheDocument();
  // The Stand leads to the last card with something to hear.
  const stand = screen.getByRole("navigation", { name: "Stand des Songs" });
  expect(within(stand).getByRole("button", { name: /Aufnahme/ })).toBeEnabled();
});

test("a finished recording says nothing about a rest", async () => {
  open(thread({ items: [item("recording", { ref: "r1" })] }));
  const rec = await card("Aufnahme");
  expect(within(rec).queryByText(/Der Rest/)).toBeNull();
});

test("Hinweis: the problem, and one tap sends its fix with the markers it is about", async () => {
  const mark = {
    kind: "line",
    ref: "l1",
    line: 7,
    label: "Strophe 2, Zeile 3",
  };
  const { calls } = open(
    thread({
      items: [
        item("note", {
          text: "In Strophe 2 fehlt eine Zeile. Nochmal versuchen?",
          data: { fix: "Bitte Aufnahme 2 nochmal." },
        }),
        item("note", { text: "Der Titel ist sehr lang." }),
        item("note", {
          text: "Die Zeile liess sich nicht umschreiben.",
          data: { fix: "Lieber ein See.", marks: [mark] },
        }),
      ],
    }),
    { "POST /api/songs/s1/messages": () => undefined },
  );
  const [withFix, without, withMarks] = await screen.findAllByRole("article", {
    name: "Hinweis",
  });
  expect(
    within(withFix).getByText(
      "In Strophe 2 fehlt eine Zeile. Nochmal versuchen?",
    ),
  ).toBeInTheDocument();
  expect(within(without).queryByRole("button")).not.toBeInTheDocument();
  fireEvent.click(
    within(withFix).getByRole("button", { name: "Nochmal versuchen" }),
  );
  await waitFor(() => expect(said(calls)).toHaveLength(1));
  expect(said(calls)[0]).toEqual({
    text: "Bitte Aufnahme 2 nochmal.",
    marks: [],
  });
  fireEvent.click(
    within(withMarks).getByRole("button", { name: "Nochmal versuchen" }),
  );
  await waitFor(() => expect(said(calls)).toHaveLength(2));
  expect(said(calls)[1]).toEqual({ text: "Lieber ein See.", marks: [mark] });
});

test("the last answer's suggestions can be tapped instead of typing", async () => {
  const held = thread({
    items: [
      item("assistant", { text: "Alt.", data: { suggestions: ["Veraltet"] } }),
      item("lyrics", { ref: "l1" }),
      item("assistant", {
        text: "Wie weiter?",
        data: {
          suggestions: [
            "Kürzer",
            "Etwas schneller",
            "Andere Stimme",
            "Vierter",
          ],
        },
      }),
    ],
  });
  const { calls } = open(held, {
    "POST /api/songs/s1/messages": (body) => {
      held.items = [
        ...held.items,
        item("user", { text: (body as { text: string }).text }),
      ];
      held.answering = true;
      return undefined;
    },
    "POST /api/songs/s1/cancel": () => {
      held.answering = false;
      return undefined;
    },
  });
  const says = await screen.findByRole("group", { name: "Vorschläge" });
  expect(
    within(says)
      .getAllByRole("button")
      .map((b) => b.textContent),
  ).toEqual(["Kürzer", "Etwas schneller", "Andere Stimme"]);
  fireEvent.click(
    within(says).getByRole("button", { name: "Etwas schneller" }),
  );
  // The server says an answer is being written now, and it can be stopped.
  expect(
    await screen.findByRole("status", { name: "Die Antwort wird geschrieben" }),
  ).toBeInTheDocument();
  expect(said(calls)[0]).toEqual({ text: "Etwas schneller", marks: [] });
  expect(screen.queryByRole("group", { name: "Vorschläge" })).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "Antwort abbrechen" }));
  // Stopped: the user's message stays the last word, and nothing says an answer is coming.
  await waitFor(() =>
    expect(
      screen.queryByRole("status", { name: "Die Antwort wird geschrieben" }),
    ).toBeNull(),
  );
  expect(
    screen.queryByRole("button", { name: "Antwort abbrechen" }),
  ).toBeNull();
  expect(screen.getByText("Etwas schneller")).toBeInTheDocument();
  // The answer is stopped, not a recording.
  expect(
    callsTo(calls, "POST", "/api/songs/s1/cancel").map((c) => c.body),
  ).toEqual([{ what: "answer" }]);
});

test("an answer is being written for as long as the server says so, whatever came last", async () => {
  const held = thread({
    answering: true,
    items: [
      item("user", { text: "Lieber ein See." }),
      // Cards of the running turn are there already.
      item("assistant", { text: "Ich schreibe den Text um." }),
      item("lyrics", { ref: "l2" }),
    ],
  });
  const { routes } = open(held);
  expect(
    await screen.findByRole("status", { name: "Die Antwort wird geschrieben" }),
  ).toBeInTheDocument();
  expect(await card("Text")).toBeInTheDocument();
  expect(
    screen.getByRole("button", { name: "Antwort abbrechen" }),
  ).toBeInTheDocument();

  routes["GET /api/songs/s1"] = () => ({ ...held, answering: false });
  FakeEventSource.all.forEach((s) => s.emit("changed"));
  await waitFor(() =>
    expect(
      screen.queryByRole("status", { name: "Die Antwort wird geschrieben" }),
    ).toBeNull(),
  );
  expect(
    screen.queryByRole("button", { name: "Antwort abbrechen" }),
  ).toBeNull();
  expect(screen.getByRole("article", { name: "Text" })).toBeInTheDocument();
});

test("the thread is read again when the server says it changed", async () => {
  const { calls, routes } = open(
    thread({ items: [item("assistant", { text: "Ich schreibe den Text." })] }),
  );
  expect(await screen.findByText("Ich schreibe den Text.")).toBeInTheDocument();
  expect(FakeEventSource.all.map((s) => s.url)).toContain(
    "/api/songs/s1/events",
  );
  routes["GET /api/songs/s1"] = () =>
    thread({
      song: song({ title: "Kurz nach elf" }),
      items: [
        item("assistant", { text: "Ich schreibe den Text." }),
        item("lyrics", { ref: "l1" }),
      ],
    });
  const before = callsTo(calls, "GET", "/api/songs/s1").length;
  FakeEventSource.all.forEach((s) => s.emit("changed"));
  expect(await card("Text")).toBeInTheDocument();
  expect(screen.getByText("Kurz nach elf")).toBeInTheDocument();
  expect(callsTo(calls, "GET", "/api/songs/s1").length).toBeGreaterThan(before);

  // A stream that stands again is a reason to read as well: a change may have been missed while it was down.
  routes["GET /api/songs/s1"] = () =>
    thread({ items: [item("assistant", { text: "Der Stil steht." })] });
  FakeEventSource.all.forEach((s) => s.emit("open"));
  expect(await screen.findByText("Der Stil steht.")).toBeInTheDocument();
});

test("a request that fails is one quiet line with a retry, in the interface's words", async () => {
  vi.spyOn(console, "error").mockImplementation(() => {});
  const held = thread({ items: [item("lyrics", { ref: "l2" })] });
  const { calls, routes } = open(held, {
    "POST /api/songs/s1/use": () => failure(),
  });
  const text = await card("Text");
  fireEvent.click(within(text).getByRole("button", { name: "Übernehmen" }));
  expect(
    await screen.findByText("Das ist gerade nicht angekommen."),
  ).toBeInTheDocument();
  expect(screen.queryByText(/the server's own words/)).toBeNull();
  expect(screen.queryByRole("dialog")).toBeNull();
  routes["POST /api/songs/s1/use"] = () => {
    held.song = song({ lyricsId: "l2" });
    return held.song;
  };
  fireEvent.click(screen.getByRole("button", { name: "Nochmal versuchen" }));
  expect(await within(text).findByText("Aktuell")).toBeInTheDocument();
  expect(screen.queryByText("Das ist gerade nicht angekommen.")).toBeNull();
  expect(callsTo(calls, "POST", "/api/songs/s1/use")).toHaveLength(2);

  // A read that fails later keeps what is shown and says the Stand may be old.
  routes["GET /api/songs/s1"] = () => failure();
  FakeEventSource.all.forEach((s) => s.emit("changed"));
  expect(
    await screen.findByText(
      "Die Verbindung ist weg, der Stand ist vielleicht alt.",
    ),
  ).toBeInTheDocument();
  expect(within(text).getByText("Aktuell")).toBeInTheDocument();
  routes["GET /api/songs/s1"] = () => held;
  fireEvent.click(screen.getByRole("button", { name: "Nochmal versuchen" }));
  await waitFor(() =>
    expect(screen.queryByText(/Die Verbindung ist weg/)).toBeNull(),
  );
});

test("a song that does not load says so, with a retry and a way back", async () => {
  vi.spyOn(console, "error").mockImplementation(() => {});
  const { routes } = open(thread(), {
    "GET /api/songs/s1": () => failure(404),
  });
  expect(
    await screen.findByText("Dieser Song liess sich nicht holen."),
  ).toBeInTheDocument();
  expect(screen.getByRole("link", { name: "Zum Start" })).toHaveAttribute(
    "href",
    "/",
  );
  expect(screen.queryByRole("textbox", { name: "Nachricht" })).toBeNull();
  routes["GET /api/songs/s1"] = () =>
    thread({ items: [item("assistant", { text: "Da ist er." })] });
  fireEvent.click(screen.getByRole("button", { name: "Nochmal versuchen" }));
  expect(await screen.findByText("Da ist er.")).toBeInTheDocument();
  expect(screen.queryByText("Dieser Song liess sich nicht holen.")).toBeNull();
});

test("deleting asks once, inline, then leads to the Start", async () => {
  vi.spyOn(console, "error").mockImplementation(() => {});
  const { calls, routes } = open(
    thread({ items: [item("recording", { ref: "r1" })] }),
    {
      "DELETE /api/songs/s1": () => failure(),
      "GET /api/songs": () => [],
    },
  );
  const rec = await card("Aufnahme");
  fireEvent.click(
    within(rec).getByRole("button", { name: "Aufnahme 1 abspielen" }),
  );
  await screen.findByRole("region", { name: "Was gerade läuft" });

  fireEvent.click(screen.getByRole("button", { name: "Löschen" }));
  expect(callsTo(calls, "DELETE", "/api/songs/s1")).toHaveLength(0);
  expect(screen.queryByRole("dialog")).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "Doch nicht" }));
  expect(screen.queryByRole("button", { name: "Wirklich löschen" })).toBeNull();

  fireEvent.click(screen.getByRole("button", { name: "Löschen" }));
  fireEvent.click(screen.getByRole("button", { name: "Wirklich löschen" }));
  expect(await screen.findByText("Ging nicht.")).toBeInTheDocument();
  routes["DELETE /api/songs/s1"] = () => undefined;
  fireEvent.click(screen.getByRole("button", { name: "Wirklich löschen" }));
  expect(await screen.findByLabelText("Worum soll es gehen?")).toBeVisible();
  expect(window.location.pathname).toBe("/");
  expect(callsTo(calls, "DELETE", "/api/songs/s1")).toHaveLength(2);
  // What played belonged to the song: the bar goes with it.
  expect(screen.queryByRole("region", { name: "Was gerade läuft" })).toBeNull();
  expect(FakeAudio.all[0].src).toBe("");
});

test("a new song has nothing yet: the Stand says so and waits", async () => {
  open(
    thread({
      song: song({ title: "", lyricsId: "", styleId: "", takeId: "" }),
      lyrics: [lyrics("l1", BODY_1)],
      styles: [],
      recordings: [],
      items: [
        item("user", { text: "Ein Lied über den Föhn" }),
        { ...item("assistant"), kind: "upload" as never },
      ],
    }),
  );
  const stand = await screen.findByRole("navigation", {
    name: "Stand des Songs",
  });
  expect(
    within(stand)
      .getAllByRole("button")
      .map((b) => [b.textContent, (b as HTMLButtonElement).disabled]),
  ).toEqual([
    ["Noch ohne Titel", true],
    ["Textnoch offen", true],
    ["Stilnoch offen", true],
    ["Covernoch offen", true],
    ["Aufnahmenoch offen", true],
  ]);
  // A kind this page does not know yet is left out.
  expect(screen.queryAllByRole("article")).toHaveLength(0);
  expect(
    screen.queryByRole("status", { name: "Die Antwort wird geschrieben" }),
  ).toBeNull();
});
