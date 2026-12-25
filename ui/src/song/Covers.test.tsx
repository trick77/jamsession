import {
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { expect, test } from "vitest";
import type { Sheet, Thread } from "../api";
import App from "../App";
import { hueOf } from "../hue";
import { callsTo, failure, serve } from "../test/fakes";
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
  screen.findByRole("navigation", { name: "Where the song stands" });

test("Cover: the picture, what it shows, Current or Use this, the machine's words under Details", async () => {
  const held = thread({
    song: song({ coverId: "c1" }),
    covers: [
      cover(),
      cover({ id: "c2", baseId: "c1", summary: "The same train, darker." }),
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
      name: "Cover: A train rides through the night.",
    }),
  ).toHaveAttribute("src", "/api/covers/c1/image");
  expect(
    within(first).getByText("A train rides through the night."),
  ).toBeVisible();
  expect(within(first).getByText("Current")).toBeInTheDocument();
  // Nothing is off: no warning, no hint.
  expect(within(first).queryByText(/The picture says/)).toBeNull();
  expect(within(first).queryByText(/title has changed/)).toBeNull();
  // The machine's words wait under Details.
  expect(screen.queryByText(/night train/)).toBeNull();
  fireEvent.click(within(first).getByRole("button", { name: "Details" }));
  expect(
    within(first).getByText(
      "a night train crossing a viaduct, deep blue, one warm light",
    ),
  ).toBeInTheDocument();
  expect(within(first).getByText("Painted by painter-1")).toBeInTheDocument();

  expect(
    within(second).getByRole("img", { name: "Cover: The same train, darker." }),
  ).toHaveAttribute("src", "/api/covers/c2/image");
  fireEvent.click(within(second).getByRole("button", { name: "Use this" }));
  expect(await within(second).findByText("Current")).toBeInTheDocument();
  expect(
    within(first).getByRole("button", { name: "Use this" }),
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
    "The cover is being made",
  );
  expect(within(running).queryByRole("img")).toBeNull();
  expect(within(running).getByText("Running")).toBeInTheDocument();
  expect(within(queued).getByText("Waiting")).toBeInTheDocument();
  expect(
    within(running).getByText("A train rides through the night."),
  ).toBeVisible();
  // Nothing to take over yet, and nothing to look up.
  expect(
    within(running).queryByRole("button", { name: "Use this" }),
  ).toBeNull();
  expect(within(running).queryByRole("button", { name: "Details" })).toBeNull();
  // The Stand says it is on its way and leads to it.
  const part = within(await stand()).getByRole("button", { name: /Cover/ });
  expect(part).toHaveTextContent("Coverin the making");
  fireEvent.click(part);
  expect(running).toHaveClass("flash");

  fireEvent.click(
    within(running).getByRole("button", { name: "Cancel the cover" }),
  );
  // Stopped: one quiet line each, no card.
  await waitFor(() =>
    expect(screen.getAllByText("This cover was cancelled.")).toHaveLength(2),
  );
  expect(screen.queryByRole("article", { name: "Cover" })).toBeNull();
  expect(
    callsTo(calls, "POST", "/api/songs/s1/cancel").map((c) => c.body),
  ).toEqual([{ what: "cover" }]);
  expect(
    within(await stand()).getByRole("button", { name: /Cover/ }),
  ).toHaveTextContent("Coveropen");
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
  expect(within(failed).getByText("The cover did not work out.")).toBeVisible();
  expect(within(empty).getByText("The cover did not work out.")).toBeVisible();
  expect(within(failed).queryByRole("img")).toBeNull();
  fireEvent.click(within(failed).getByRole("button", { name: "Try again" }));
  await waitFor(() => expect(said(calls)).toHaveLength(1));
  expect(said(calls)[0]).toEqual({
    text: "Please try the cover again.",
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
      'The lettering "Nachtzug nach Chur" is missing from the picture.',
    ),
  ).toBeVisible();
  expect(within(unread).queryByText(/is missing from the picture/)).toBeNull();
  expect(
    within(wrong).getByText(
      'The picture says "NACHTZUG NACH CHOR" instead of "Nachtzug nach Chur".',
    ),
  ).toBeVisible();
  expect(within(right).queryByText(/The picture says/)).toBeNull();
  expect(within(unread).queryByText(/The picture says/)).toBeNull();
  expect(
    within(right).queryByRole("button", { name: "Fix the lettering" }),
  ).toBeNull();
  fireEvent.click(
    within(wrong).getByRole("button", { name: "Fix the lettering" }),
  );
  await waitFor(() => expect(said(calls)).toHaveLength(1));
  expect(said(calls)[0]).toEqual({
    text: 'The cover says "NACHTZUG NACH CHOR" instead of "Nachtzug nach Chur". Please fix the lettering.',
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
  expect(within(current).getByText("The title has changed.")).toBeVisible();
  // An older cover is history: it says nothing about today's title.
  expect(within(older).queryByText(/title has changed/)).toBeNull();
  // The lettering itself is right, so there is nothing to correct.
  expect(within(current).queryByText(/The picture says/)).toBeNull();
  fireEvent.click(
    within(current).getByRole("button", { name: "Update the title" }),
  );
  await waitFor(() => expect(said(calls)).toHaveLength(1));
  expect(said(calls)[0]).toEqual({
    text: 'The title is now "Kurz nach elf". Please update the lettering on the cover.',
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
  expect(within(current).queryByText(/title has changed/)).toBeNull();
  fireEvent.click(
    within(proposed).getByRole("button", { name: "Fix the lettering" }),
  );
  await waitFor(() => expect(said(calls)).toHaveLength(1));
  expect(said(calls)[0]).toEqual({
    text: 'Cover 3: The cover says "Nachtzug nach Chor" instead of "Nachtzug nach Chur". Please fix the lettering.',
    marks: [],
  });
});

test("No lettering is offered only where the cover has lettering", async () => {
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
    within(plain).queryByRole("button", { name: "No lettering" }),
  ).toBeNull();
  expect(within(plain).queryByRole("button", { name: "Details" })).toBeNull();
  expect(within(lettered).queryByText(/title has changed/)).toBeNull();
  fireEvent.click(
    within(lettered).getByRole("button", { name: "No lettering" }),
  );
  await waitFor(() => expect(said(calls)).toHaveLength(1));
  expect(said(calls)[0]).toEqual({
    text: "Please make the cover without lettering.",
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
    "LyricsVersion 1",
    "StyleVersion 1",
    "Coverchosen",
    "Recording1 of 3",
  ]);
  const thumb = within(nav).getByRole("button", { name: "To the cover" });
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
  expect(
    within(nav).getByRole("button", { name: "To the cover" }),
  ).toBeDisabled();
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
  const rec = await screen.findByRole("article", { name: "Recording" });
  fireEvent.click(
    within(rec).getByRole("button", { name: "Play Recording 1" }),
  );
  const bar = await screen.findByRole("region", { name: "Now playing" });
  expect(bar.querySelector("img")).toHaveAttribute(
    "src",
    "/api/covers/c1/image",
  );
});

test("Reference: what was read up, where, and one tap pins it or lets it go", async () => {
  const held = thread({
    sheets: [
      sheet({
        sources: [
          { title: "Die Gleisarbeiter", url: "https://www.example.org/wiki/x" },
          { title: "", url: "https://musik.example.com/gleis" },
          { title: "No link", url: "javascript:alert(1)" },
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
  const card = await screen.findByRole("article", { name: "Reference" });
  expect(within(card).getByText("Gleisarbeiter")).toBeVisible();
  expect(
    within(card).getByText("Rough and slow, a deep voice over an organ."),
  ).toBeVisible();
  // Read up on the web: the pages stand there, and nothing says it came from the model alone.
  expect(
    within(card).getByRole("list", { name: "Read up at" }),
  ).toBeInTheDocument();
  expect(within(card).queryByText(/the model/)).toBeNull();
  expect(
    within(card).getByRole("button", { name: "Search again" }),
  ).toBeEnabled();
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
  expect(within(card).getByText("No link")).toBeVisible();
  // The writing model's words wait under Details.
  expect(screen.queryByText(/rough baritone/)).toBeNull();
  fireEvent.click(within(card).getByRole("button", { name: "Details" }));
  expect(
    within(card).getByText(
      "slow tempo, rough baritone, sustained organ, sparse drums",
    ),
  ).toBeInTheDocument();

  fireEvent.click(within(card).getByRole("button", { name: "Pin" }));
  const kept = await within(card).findByRole("button", { name: "Pinned" });
  expect(kept).toHaveAttribute("aria-pressed", "true");
  fireEvent.click(kept);
  expect(
    await within(card).findByRole("button", { name: "Pin" }),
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
  const cards = await screen.findAllByRole("article", { name: "Reference" });
  expect(cards).toHaveLength(1);
  expect(within(cards[0]).queryByRole("list")).toBeNull();
  expect(
    within(cards[0]).queryByRole("button", { name: "Details" }),
  ).toBeNull();
  expect(
    within(cards[0]).getByRole("button", { name: "Pinned" }),
  ).toBeInTheDocument();
});

const FROM_KNOWLEDGE = "From what the model knows, the web was not searched.";
const GUESS = "A guess: the model does not know this well.";
const reads = (calls: ReturnType<typeof serve>) =>
  callsTo(calls, "GET", "/api/songs/s1").length;
const searches = (calls: ReturnType<typeof serve>) =>
  callsTo(calls, "POST", "/api/sheets/sh1/readup");

// A web search the test answers when it chooses to.
function pending() {
  let answer: (value: Sheet | Response) => void = () => {};
  const promise = new Promise<Sheet | Response>((resolve) => {
    answer = resolve;
  });
  return { promise, answer: (value: Sheet | Response) => answer(value) };
}

test("a reference from what the model knows says so; a web search rewrites it from what was found", async () => {
  const held = thread({
    sheets: [sheet({ sources: [] })],
    items: [item("sheet", { ref: "sh1" })],
  });
  const search = pending();
  const calls = open(held, {
    "POST /api/sheets/sh1/readup": () => search.promise,
  });
  const card = await screen.findByRole("article", { name: "Reference" });
  expect(within(card).getByText(FROM_KNOWLEDGE)).toBeVisible();
  expect(within(card).queryByText(GUESS)).toBeNull();
  expect(within(card).queryByRole("list")).toBeNull();
  // Known well enough: pinning is the main action, the search stands beside it.
  expect(within(card).getByRole("button", { name: "Pin" })).toHaveClass("main");
  const web = within(card).getByRole("button", { name: "Search the web" });
  expect(web).toHaveClass("ghost");
  expect(web).toBeEnabled();
  const before = reads(calls);

  fireEvent.click(web);
  // Until the answer is there the button says so and takes no second tap.
  const busy = within(card).getByRole("button", { name: "Searching the web" });
  expect(busy).toBeDisabled();
  expect(
    within(card).queryByRole("button", { name: "Search the web" }),
  ).toBeNull();
  fireEvent.click(busy);
  expect(searches(calls).map((c) => c.body)).toEqual([undefined]);
  // What stands there stays meanwhile, and nothing is read yet.
  expect(within(card).getByText(FROM_KNOWLEDGE)).toBeVisible();
  expect(reads(calls)).toBe(before);

  const found = sheet({
    summary: "Rough and slow, an organ under a deep voice, as the pages say.",
    sources: [
      { title: "Die Gleisarbeiter", url: "https://www.example.org/wiki/x" },
    ],
  });
  held.sheets = [found];
  search.answer(found);
  // The thread is read again: the card shows what the search made of the reference.
  expect(
    await within(card).findByRole("button", { name: "Search again" }),
  ).toBeEnabled();
  expect(reads(calls)).toBe(before + 1);
  expect(
    within(card).getByText(
      "Rough and slow, an organ under a deep voice, as the pages say.",
    ),
  ).toBeVisible();
  const pages = within(card).getByRole("list", { name: "Read up at" });
  expect(
    within(pages)
      .getAllByRole("link")
      .map((a) => [a.textContent, a.getAttribute("href")]),
  ).toEqual([
    ["Die Gleisarbeiterexample.org", "https://www.example.org/wiki/x"],
  ]);
  expect(within(card).queryByText(FROM_KNOWLEDGE)).toBeNull();
  expect(within(card).queryByRole("status")).toBeNull();
  expect(
    within(card).queryByRole("button", { name: "Searching the web" }),
  ).toBeNull();
  expect(searches(calls)).toHaveLength(1);
});

test("a reference the model does not know well is a guess: the search is what the card proposes", async () => {
  open(
    thread({
      sheets: [sheet({ known: false, sources: [] })],
      items: [item("sheet", { ref: "sh1" })],
    }),
  );
  const card = await screen.findByRole("article", { name: "Reference" });
  expect(within(card).getByText(GUESS)).toBeVisible();
  expect(within(card).queryByText(FROM_KNOWLEDGE)).toBeNull();
  expect(within(card).queryByRole("list")).toBeNull();
  const web = within(card).getByRole("button", { name: "Search the web" });
  expect(web).toHaveClass("main");
  expect(web).toBeEnabled();
  // It can be pinned all the same, as the lesser action.
  const pin = within(card).getByRole("button", { name: "Pin" });
  expect(pin).toHaveClass("ghost");
  expect(pin).toHaveAttribute("aria-pressed", "false");
});

test.each([
  [409, "Web search is not set up here."],
  [422, "The web had nothing on this."],
  [500, "The search did not get through just now."],
])(
  "a web search answered with %i says why in one line and leaves the reference as it was",
  async (status, message) => {
    const calls = open(
      thread({
        sheets: [sheet({ sources: [] })],
        items: [item("sheet", { ref: "sh1" })],
      }),
      { "POST /api/sheets/sh1/readup": () => failure(status) },
    );
    const card = await screen.findByRole("article", { name: "Reference" });
    const before = reads(calls);
    fireEvent.click(
      within(card).getByRole("button", { name: "Search the web" }),
    );
    expect(await within(card).findByRole("status")).toHaveTextContent(message);
    expect(screen.queryByText(/the server's own words/)).toBeNull();
    // The search can be asked for again, and the page's own retry line stays away.
    expect(
      await within(card).findByRole("button", { name: "Search the web" }),
    ).toBeEnabled();
    expect(screen.queryByRole("button", { name: "Try again" })).toBeNull();
    // Nothing changed, so nothing is read again.
    expect(within(card).getByText(FROM_KNOWLEDGE)).toBeVisible();
    expect(within(card).queryByRole("list")).toBeNull();
    expect(searches(calls)).toHaveLength(1);
    expect(reads(calls)).toBe(before);
  },
);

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
    name: "Style",
  });
  expect(
    within(first).getByText("Version 1, after the reference: Gleisarbeiter"),
  ).toBeVisible();
  expect(within(second).getByText("Version 2")).toBeVisible();
  expect(within(third).getByText("Version 3")).toBeVisible();
  // A cover the thread does not hold shows nothing.
  expect(screen.queryByRole("article", { name: "Cover" })).toBeNull();
});
