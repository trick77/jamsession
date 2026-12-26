import {
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { expect, test, vi } from "vitest";
import type { Thread } from "./api";
import App from "./App";
import { MAX_TUNE_BYTES } from "./audio";
import { callsTo, dragged, failure, serve } from "./test/fakes";
import { item, recording, song, take, thread, tune } from "./test/fixtures";

type Routes = Record<string, (body: unknown) => unknown>;

const MP3 = new File(["la la la"], "Möwe im Wind.mp3", { type: "audio/mpeg" });
const PDF = new File(["%PDF"], "bill.pdf", { type: "application/pdf" });
const DROP = "Drop it, and the song follows its tune";
const NOT_AUDIO =
  "That is not a recording. Try an audio file, an MP3 for example.";

const accepted = () => new Response("{}", { status: 202 });

function start(routes: Routes = {}) {
  const calls = serve({
    "GET /api/songs": () => [],
    "GET /api/artists": () => [],
    "GET /api/sheets?pinned=1": () => [],
    "GET /api/ideas": () => ({ seq: 0, ideas: [], refreshing: false }),
    "POST /api/songs": () => song({ id: "new" }),
    "GET /api/songs/new": () =>
      thread({ song: song({ id: "new" }), recordings: [] }),
    ...routes,
  });
  render(<App />);
  return calls;
}

function open(held: Thread, more: Routes = {}) {
  const calls = serve({
    "GET /api/songs/s1": () => held,
    "GET /api/status": () => ({
      worker: "busy",
      model: "m",
      waiting: 0,
      tunes: true,
    }),
    ...more,
  });
  window.history.replaceState(null, "", "/songs/s1");
  render(<App />);
  return calls;
}

const idea = () => screen.getByLabelText("What is it about?");
const send = () => screen.getByRole("button", { name: "Start the song" });
const card = (name: string) => screen.findByRole("article", { name });
const stand = () =>
  screen.findByRole("navigation", { name: "Where the song stands" });
const picker = () =>
  document.querySelector<HTMLInputElement>(
    '.dock input[type="file"], .ask input[type="file"]',
  )!;

test("Start: a dropped recording is held beside the field and follows the new song", async () => {
  const calls = start({ "POST /api/songs/new/tune": accepted });
  await screen.findByText("Your songs gather here");
  // Dragged text is none of the page's business.
  fireEvent.dragEnter(document.body, {
    dataTransfer: { types: ["text/plain"] },
  });
  expect(screen.queryByText(DROP)).not.toBeInTheDocument();
  fireEvent.dragEnter(document.body, dragged());
  // Dragged out again, then in and dropped.
  fireEvent.dragLeave(screen.getByText(DROP).closest(".drop")!);
  expect(screen.queryByText(DROP)).not.toBeInTheDocument();
  fireEvent.dragEnter(document.body, dragged());
  // The browser would open the file otherwise.
  expect(fireEvent.dragOver(document.body, dragged())).toBe(false);
  expect(fireEvent.drop(document.body, dragged(PDF, MP3))).toBe(false);
  expect(screen.queryByText(DROP)).not.toBeInTheDocument();

  const chip = screen.getByRole("button", {
    name: "Remove the tune Möwe im Wind.mp3",
  });
  fireEvent.click(chip);
  expect(chip).not.toBeInTheDocument();
  fireEvent.change(picker(), { target: { files: [MP3] } });
  // A tune alone does not start a song.
  expect(send()).toBeDisabled();
  expect(idea()).toHaveFocus();
  fireEvent.change(idea(), { target: { value: "Ein Lied" } });
  fireEvent.click(send());
  await stand();
  expect(callsTo(calls, "POST", "/api/songs")[0].body).toEqual({
    text: "Ein Lied",
    artist: "",
    tune: true,
  });
  const [sent] = callsTo(calls, "POST", "/api/songs/new/tune");
  expect(sent.body).toBe(MP3);
  expect(sent.headers.get("Content-Type")).toBe("audio/mpeg");
  expect(sent.headers.get("X-File-Name")).toBe("M%C3%B6we%20im%20Wind.mp3");
});

test("Start: anything but audio, and a file too large, is refused in plain words", async () => {
  start();
  await screen.findByText("Your songs gather here");
  fireEvent.drop(document.body, dragged(PDF));
  expect(screen.getByText(NOT_AUDIO)).toBeInTheDocument();
  const large = new File(["x"], "long.wav", { type: "audio/wav" });
  Object.defineProperty(large, "size", { value: MAX_TUNE_BYTES + 1 });
  fireEvent.drop(document.body, dragged(large));
  expect(screen.queryByText(NOT_AUDIO)).not.toBeInTheDocument();
  expect(
    screen.getByText("That file is too large. Up to 100 MB works."),
  ).toBeInTheDocument();
  expect(
    screen.queryByRole("button", { name: /^Remove the tune/ }),
  ).not.toBeInTheDocument();
});

test("Start: a tune that does not get through is sent again without a second song, or left out", async () => {
  vi.spyOn(console, "error").mockImplementation(() => {});
  const calls = start({
    "POST /api/songs/new/tune": () => failure(),
    "POST /api/songs/new/cancel": () => undefined,
  });
  await screen.findByText("Your songs gather here");
  fireEvent.drop(document.body, dragged(MP3));
  fireEvent.change(idea(), { target: { value: "Ein Lied" } });
  fireEvent.click(send());
  const failed = "The song has started, but the tune did not get through.";
  await screen.findByText(failed);
  fireEvent.click(screen.getByRole("button", { name: "Try again" }));
  await waitFor(() =>
    expect(callsTo(calls, "POST", "/api/songs/new/tune")).toHaveLength(2),
  );
  await screen.findByText(failed);
  fireEvent.click(screen.getByRole("button", { name: "Go on without it" }));
  await stand();
  expect(callsTo(calls, "POST", "/api/songs")).toHaveLength(1);
  // The first recording waits for a tune that will not come: it is told so.
  expect(callsTo(calls, "POST", "/api/songs/new/cancel")[0].body).toEqual({
    what: "tune",
  });
});

test("Start: going on without a tune that is still being sent gives the sending up first", async () => {
  const calls = start({
    // It never answers: only giving it up ends it.
    "POST /api/songs/new/tune": () => new Promise(() => {}),
    "POST /api/songs/new/cancel": () => {
      const [sent] = callsTo(calls, "POST", "/api/songs/new/tune");
      expect(sent.signal?.aborted).toBe(true);
      return undefined;
    },
  });
  await screen.findByText("Your songs gather here");
  fireEvent.drop(document.body, dragged(MP3));
  fireEvent.change(idea(), { target: { value: "Ein Lied" } });
  fireEvent.click(send());
  fireEvent.click(
    await screen.findByRole("button", { name: "Go on without it" }),
  );
  await stand();
  expect(callsTo(calls, "POST", "/api/songs/new/cancel")).toHaveLength(1);
});

test("song: a file that broke off, or came after its waiting was cancelled, says so and can be sent again", async () => {
  vi.spyOn(console, "error").mockImplementation(() => {});
  let status = 400;
  const calls = open(thread(), {
    "POST /api/songs/s1/tune": () => failure(status),
  });
  await stand();
  fireEvent.drop(document.body, dragged(MP3));
  await screen.findByText("The recording did not arrive whole.");
  status = 409;
  fireEvent.click(await screen.findByRole("button", { name: "Try again" }));
  await screen.findByText(/^The song went on without that recording/);
  expect(callsTo(calls, "POST", "/api/songs/s1/tune")).toHaveLength(2);
});

test("song: a file dropped the moment the page is there is not lost", async () => {
  const calls = open(thread(), { "POST /api/songs/s1/tune": accepted });
  const shown = new MutationObserver(() => {
    if (!document.querySelector(".stand")) return;
    shown.disconnect();
    fireEvent.drop(document.body, dragged(MP3));
  });
  shown.observe(document.body, { childList: true, subtree: true });
  await stand();
  expect(callsTo(calls, "POST", "/api/songs/s1/tune")).toHaveLength(1);
});

test("song: a dropped recording is sent at once;the server's refusal reads in plain words", async () => {
  vi.spyOn(console, "error").mockImplementation(() => {});
  const held = thread();
  let answer: () => Response | Promise<Response> = () => {
    held.tunes = [tune({ status: "listening" })];
    held.items = [item("tune", { ref: "tu1" })];
    return accepted();
  };
  const calls = open(held, { "POST /api/songs/s1/tune": () => answer() });
  await stand();
  fireEvent.dragEnter(document.body, dragged());
  expect(screen.getByText(DROP)).toBeInTheDocument();
  fireEvent.drop(document.body, dragged(MP3));
  expect(screen.getByText('Sending "Möwe im Wind.mp3"…')).toBeInTheDocument();
  expect(await card("Tune")).toBeInTheDocument();
  expect(screen.queryByText(/^Sending/)).not.toBeInTheDocument();
  expect(callsTo(calls, "POST", "/api/songs/s1/tune")[0].body).toBe(MP3);

  fireEvent.drop(document.body, dragged(PDF));
  expect(screen.getByText(NOT_AUDIO)).toBeInTheDocument();
  expect(callsTo(calls, "POST", "/api/songs/s1/tune")).toHaveLength(1);

  answer = () => failure(415);
  fireEvent.change(picker(), { target: { files: [MP3] } });
  expect(await screen.findByText(NOT_AUDIO)).toBeInTheDocument();
  expect(
    screen.queryByRole("button", { name: "Try again" }),
  ).not.toBeInTheDocument();

  // Anything else may go through the next time.
  answer = () => failure();
  fireEvent.change(picker(), { target: { files: [MP3] } });
  const again = await screen.findByRole("button", { name: "Try again" });
  answer = accepted;
  fireEvent.click(again);
  await waitFor(() =>
    expect(callsTo(calls, "POST", "/api/songs/s1/tune")).toHaveLength(4),
  );
});

test("Tune card, listening: what waits for it says so, and it can be stopped", async () => {
  const held = thread({
    tunes: [tune({ status: "listening", seconds: 0, bpm: 0, keyscale: "" })],
    recordings: [
      recording({
        status: "queued",
        tuneId: "tu1",
        takes: [take("t1", { status: "queued", hasAudio: false })],
      }),
    ],
    items: [item("tune", { ref: "tu1" }), item("recording", { ref: "r1" })],
  });
  const calls = open(held, {
    "POST /api/songs/s1/cancel": () => {
      held.tunes = [tune({ status: "cancelled" })];
      return undefined;
    },
  });
  const listening = await card("Tune");
  expect(within(listening).getByText("Moonlight.mp3")).toBeInTheDocument();
  expect(
    within(listening).getByText("Listening to the tune…"),
  ).toBeInTheDocument();
  expect(
    within(listening).getByText(/^The recording waits for it/),
  ).toBeInTheDocument();
  expect(
    within(await card("Progress")).getByText(/once the tune has been listened/),
  ).toBeInTheDocument();
  expect(
    within(await stand()).getByRole("button", { name: /Tune/ }),
  ).toHaveTextContent("Tunelistening");
  fireEvent.click(within(listening).getByRole("button", { name: "Stop" }));
  expect(
    await screen.findByText('Stopped listening to "Moonlight.mp3".'),
  ).toBeInTheDocument();
  // This one only: another tune may be listened to as well.
  expect(callsTo(calls, "POST", "/api/songs/s1/cancel")[0].body).toEqual({
    what: "tune",
    tuneId: "tu1",
  });
  expect(
    within(await stand()).queryByRole("button", { name: /Tune/ }),
  ).not.toBeInTheDocument();
});

test("Tune card, listening while the Mac is asleep: says when it goes on", async () => {
  open(
    thread({
      tunes: [tune({ status: "listening" })],
      items: [item("tune", { ref: "tu1" })],
    }),
    { "GET /api/status": () => ({ worker: "away", tunes: false }) },
  );
  expect(
    await within(await card("Tune")).findByText(/^The Mac is asleep/),
  ).toBeInTheDocument();
});

test("Tune card, ready: plain words on the card, a musician's under Details, sung higher or lower", async () => {
  const held = thread({
    song: song({ tuneId: "tu1" }),
    tunes: [tune({ octaves: 1 }), tune({ id: "tu2", name: "Other.wav" })],
    items: [item("tune", { ref: "tu1" }), item("tune", { ref: "tu2" })],
  });
  const calls = open(held, {
    "POST /api/songs/s1/tune/octaves": (body) => {
      const { octaves } = body as { octaves: number };
      held.tunes = [tune({ octaves }), held.tunes[1]];
      return held.tunes[0];
    },
    "POST /api/songs/s1/use": (body) => {
      held.song = song(body as { tuneId: string });
      return held.song;
    },
  });
  const [first, second] = await screen.findAllByRole("article", {
    name: "Tune",
  });
  expect(
    within(first).getByText("3:42, rather fast, in a minor key"),
  ).toBeInTheDocument();
  expect(within(first).getByText("Current")).toBeInTheDocument();
  expect(screen.queryByText(/BPM/)).not.toBeInTheDocument();
  // The top of the song names it and leads to its card. Only a file's name is cut there where it gets long.
  const named = within(await stand()).getByRole("button", {
    name: /Moonlight/,
  });
  expect((await stand()).querySelectorAll(".part.named")).toHaveLength(1);
  expect(named).toHaveClass("named");
  fireEvent.click(named);
  expect(first).toHaveClass("flash");

  fireEvent.click(within(first).getByRole("button", { name: "Details" }));
  expect(within(first).getByText("128 BPM, A minor, 4/4")).toBeInTheDocument();
  expect(
    within(first).getByText("Sung 1 octave higher than in the recording."),
  ).toBeInTheDocument();
  const higher = within(first).getByRole("button", { name: "Sing it higher" });
  fireEvent.click(higher);
  await within(first).findByText(
    "Sung 2 octaves higher than in the recording.",
  );
  expect(higher).toBeDisabled();
  fireEvent.click(within(first).getByRole("button", { name: "Sing it lower" }));
  await within(first).findByText("Sung 1 octave higher than in the recording.");
  expect(
    callsTo(calls, "POST", "/api/songs/s1/tune/octaves").map((c) => c.body),
  ).toEqual([{ octaves: 2 }, { octaves: 1 }]);

  // Another one can be used; only the current one is sung higher or lower, or taken off.
  fireEvent.click(within(second).getByRole("button", { name: "Details" }));
  expect(
    within(second).queryByRole("button", { name: /Sing it|Record without/ }),
  ).not.toBeInTheDocument();
  fireEvent.click(within(second).getByRole("button", { name: "Use this" }));
  expect(await within(second).findByText("Current")).toBeInTheDocument();
  expect(callsTo(calls, "POST", "/api/songs/s1/use")[0].body).toEqual({
    tuneId: "tu2",
  });
});

test("Record without it takes the tune off, then asks for a recording; the take says what it follows", async () => {
  const held = thread({
    song: song({ tuneId: "tu1" }),
    tunes: [tune()],
    recordings: [recording({ tuneId: "tu1" })],
    items: [item("tune", { ref: "tu1" }), item("recording", { ref: "r1" })],
  });
  const calls = open(held, {
    "POST /api/songs/s1/use": () => {
      held.song = song();
      return held.song;
    },
    "POST /api/songs/s1/messages": () => undefined,
  });
  const rec = await card("Recording");
  expect(within(rec).getByText("1 of 3")).toBeInTheDocument();
  fireEvent.click(
    within(await card("Tune")).getByRole("button", {
      name: "Record without it",
    }),
  );
  expect(
    await within(rec).findByText("still follows the tune you took off"),
  ).toHaveClass("warn");
  expect(
    calls.filter((c) => c.method === "POST").map((c) => [c.path, c.body]),
  ).toEqual([
    ["/api/songs/s1/use", { noTune: true }],
    ["/api/songs/s1/messages", { text: "Please record again.", marks: [] }],
  ]);
});

test("a take made before the tune does not follow it and offers to record again", async () => {
  open(
    thread({
      song: song({ tuneId: "tu1" }),
      tunes: [tune()],
      items: [item("recording", { ref: "r1" })],
    }),
  );
  const rec = await card("Recording");
  expect(within(rec).getByText("does not follow the tune")).toHaveClass("warn");
  expect(
    within(rec).getByRole("button", { name: "Record again" }),
  ).toBeInTheDocument();
});

test("a failed tune offers to pick another recording and leaves the reason to the server's note", async () => {
  const reason = "I could not hear a melody to follow in that file.";
  const calls = open(
    thread({
      tunes: [tune({ status: "failed" })],
      items: [item("tune", { ref: "tu1" }), item("note", { text: reason })],
    }),
    { "POST /api/songs/s1/tune": accepted },
  );
  const failed = await card("Tune");
  expect(failed).toHaveTextContent("The song does not follow this one.");
  const note = await card("Note");
  expect(note).toHaveTextContent(reason);
  expect(within(note).queryByRole("button")).not.toBeInTheDocument();
  const input = failed.querySelector<HTMLInputElement>('input[type="file"]')!;
  const click = vi.spyOn(input, "click");
  fireEvent.click(
    within(failed).getByRole("button", { name: "Pick another recording" }),
  );
  expect(click).toHaveBeenCalledTimes(1);
  fireEvent.change(input, { target: { files: [MP3] } });
  await waitFor(() =>
    expect(callsTo(calls, "POST", "/api/songs/s1/tune")).toHaveLength(1),
  );
});
