import {
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { expect, test, vi } from "vitest";
import type { Take, Thread } from "../api";
import App from "../App";
import { callsTo, FakeAudio, FakeEventSource, serve } from "../test/fakes";
import { item, LINES, recording, take, thread } from "../test/fixtures";

type Routes = Record<string, (body: unknown) => unknown>;

// Opens the song's page on a server that holds the given thread and takes what is said. The routes stay live.
function open(held: Thread) {
  const routes: Routes = {
    "GET /api/songs/s1": () => held,
    "GET /api/status": () => ({ worker: "busy", model: "m", waiting: 0 }),
    "POST /api/songs/s1/messages": () => undefined,
  };
  const calls = serve(routes);
  window.history.replaceState(null, "", "/songs/s1");
  render(<App />);
  return { calls, routes };
}

// The same entry in every answer: a card stays the card it was when the thread is read again.
const entry = item("recording", { ref: "r1" });

// A thread whose one recording has the given takes.
function held(takes: Take[], over: Parameters<typeof recording>[0] = {}) {
  return thread({
    items: [entry],
    recordings: [recording({ takes, ...over })],
  });
}

const heard = () => take("t1", { align: "done", lines: LINES, fidelity: 0.8 });
const card = () => screen.findByRole("article", { name: "Aufnahme" });
const bar = () => screen.findByRole("region", { name: "Was gerade läuft" });
const said = (calls: ReturnType<typeof serve>) =>
  callsTo(calls, "POST", "/api/songs/s1/messages").map((c) => c.body);
const changed = () => FakeEventSource.all.forEach((s) => s.emit("changed"));

async function unfold() {
  const rec = await card();
  fireEvent.click(within(rec).getByRole("button", { name: "Text mitlesen" }));
  return {
    rec,
    block: within(rec).getByRole("group", { name: "Text zum Mitlesen" }),
  };
}

test("Text mitlesen unfolds the take's lines under their headings; a take without lines offers nothing", async () => {
  open(held([heard(), take("t2", { seconds: 188 })]));
  const rec = await card();
  expect(
    within(rec).queryByRole("group", { name: "Text zum Mitlesen" }),
  ).not.toBeInTheDocument();
  const toggle = within(rec).getByRole("button", { name: "Text mitlesen" });
  expect(toggle).toHaveAttribute("aria-expanded", "false");
  fireEvent.click(toggle);
  expect(toggle).toHaveAttribute("aria-expanded", "true");
  const block = within(rec).getByRole("group", { name: "Text zum Mitlesen" });
  expect([...block.querySelectorAll(".tag")].map((t) => t.textContent)).toEqual(
    ["Strophe 1", "Refrain", "Strophe 2"],
  );
  expect(
    within(block)
      .getAllByRole("button")
      .map((b) => b.textContent),
  ).toEqual([
    "Gleis sieben, kurz nach elf",
    "Der Kaffee kalt, die Stadt wird klein",
    "Nachtzug nach Chur",
    "(nach Chur)",
    "Ein Fremder summt ein altes Lied",
  ]);
  // A backing line is set apart, an unsure one is not; nothing is current while nothing plays.
  expect(within(block).getByText("(nach Chur)")).toHaveClass("back");
  expect(
    within(block).getByText("Der Kaffee kalt, die Stadt wird klein").className,
  ).toBe("ln");
  expect(block.querySelector("[aria-current]")).toBeNull();
  // No measure of the take shows on the card.
  expect(rec).not.toHaveTextContent(/80|0[.,]8/);

  // The other take was never listened to.
  fireEvent.click(
    within(rec).getByRole("button", { name: "1 weitere anhören" }),
  );
  fireEvent.click(within(rec).getByRole("button", { name: /Aufnahme 2/ }));
  expect(
    within(rec).queryByRole("button", { name: "Text mitlesen" }),
  ).not.toBeInTheDocument();
  expect(
    within(rec).queryByRole("group", { name: "Text zum Mitlesen" }),
  ).not.toBeInTheDocument();
  // Back on the first one the text is still unfolded, and folds again.
  fireEvent.click(within(rec).getByRole("button", { name: /Aufnahme 1/ }));
  fireEvent.click(within(rec).getByRole("button", { name: "Text mitlesen" }));
  expect(
    within(rec).queryByRole("group", { name: "Text zum Mitlesen" }),
  ).not.toBeInTheDocument();
});

test("the line being sung is highlighted and kept in view inside the block, the page stays", async () => {
  open(held([heard()]));
  const { rec, block } = await unfold();
  // jsdom lays nothing out: every line is 30 high, the block shows 100.
  vi.spyOn(HTMLElement.prototype, "offsetTop", "get").mockImplementation(
    function (this: HTMLElement) {
      return [...block.querySelectorAll(".ln")].indexOf(this) * 30;
    },
  );
  vi.spyOn(HTMLElement.prototype, "offsetHeight", "get").mockReturnValue(30);
  vi.spyOn(HTMLElement.prototype, "clientHeight", "get").mockReturnValue(100);
  const current = () => block.querySelector("[aria-current]")?.textContent;
  const scrolls = vi.mocked(window.scrollTo).mock.calls.length;

  fireEvent.click(
    within(rec).getByRole("button", { name: "Aufnahme 1 abspielen" }),
  );
  const audio = FakeAudio.all[0];
  expect(current()).toBeUndefined();
  audio.reach(13);
  await waitFor(() => expect(current()).toBe("Gleis sieben, kurz nach elf"));
  // The lead, not the backing line sung with it.
  audio.reach(44);
  await waitFor(() => expect(current()).toBe("Nachtzug nach Chur"));
  expect(block.querySelectorAll("[aria-current]")).toHaveLength(1);
  // The third line, centred: 60 - (100 - 30) / 2.
  expect(block.scrollTop).toBe(25);
  audio.reach(72);
  await waitFor(() =>
    expect(current()).toBe("Ein Fremder summt ein altes Lied"),
  );
  expect(block.scrollTop).toBe(85);
  // An instrumental part: nothing is current, and the block stays where it was.
  audio.reach(120);
  await waitFor(() => expect(current()).toBeUndefined());
  expect(block.scrollTop).toBe(85);
  expect(Element.prototype.scrollIntoView).not.toHaveBeenCalled();
  expect(window.scrollTo).toHaveBeenCalledTimes(scrolls);

  // Paused, the line stays marked; another take playing marks none here.
  audio.reach(41);
  await waitFor(() => expect(current()).toBe("Nachtzug nach Chur"));
  fireEvent.click(within(rec).getByRole("button", { name: "Pause" }));
  expect(current()).toBe("Nachtzug nach Chur");
});

test("a tap on a line plays from there; a line that is not sung cannot be tapped", async () => {
  open(held([heard()]));
  const { block } = await unfold();
  fireEvent.click(
    within(block).getByRole("button", {
      name: "Ein Fremder summt ein altes Lied",
    }),
  );
  const audio = FakeAudio.all[0];
  expect(audio.src).toBe("/api/takes/t1/audio");
  expect(audio.currentTime).toBe(70);
  expect(audio.play).toHaveBeenCalledTimes(1);
  expect(
    within(block).getByRole("button", {
      name: "Ein Fremder summt ein altes Lied",
    }),
  ).toHaveAttribute("aria-current", "true");
  expect(await bar()).toHaveTextContent("Ein Fremder summt ein altes Lied");

  const unsung = within(block).getByText("Draussen ziehen Dörfer ohne Namen");
  expect(unsung.tagName).toBe("P");
  expect(unsung).toHaveClass("off");
  expect(unsung).toHaveTextContent("nicht gesungen");
  expect(within(block).getAllByText("nicht gesungen")).toHaveLength(1);
  expect(
    within(block).queryByRole("button", { name: /Draussen/ }),
  ).not.toBeInTheDocument();
  fireEvent.click(unsung);
  expect(audio.currentTime).toBe(70);
  expect(audio.play).toHaveBeenCalledTimes(1);
});

test("while the app listens the take says so in one line; a listening that failed shows nothing", async () => {
  const { routes } = open(
    held([take("t1", { align: "running" }), take("t2", { align: "queued" })]),
  );
  const rec = await card();
  const listening = "Hört nach, wo welche Zeile gesungen wird.";
  expect(within(rec).getByText(listening)).toBeInTheDocument();
  expect(
    within(rec).queryByRole("button", { name: "Text mitlesen" }),
  ).not.toBeInTheDocument();
  // The take can be heard meanwhile.
  expect(
    within(rec).getByRole("button", { name: "Aufnahme 1 abspielen" }),
  ).toBeEnabled();
  fireEvent.click(
    within(rec).getByRole("button", { name: "1 weitere anhören" }),
  );
  fireEvent.click(within(rec).getByRole("button", { name: /Aufnahme 2/ }));
  expect(within(rec).getByText(listening)).toBeInTheDocument();

  // Done for the first, failed for the second, which is the one shown.
  routes["GET /api/songs/s1"] = () =>
    held([heard(), take("t2", { align: "failed" })]);
  changed();
  await waitFor(() =>
    expect(within(rec).queryByText(listening)).not.toBeInTheDocument(),
  );
  expect(
    within(rec).queryByRole("button", { name: "Text mitlesen" }),
  ).not.toBeInTheDocument();
  fireEvent.click(within(rec).getByRole("button", { name: /Aufnahme 1/ }));
  expect(
    within(rec).getByRole("button", { name: "Text mitlesen" }),
  ).toBeInTheDocument();
  expect(within(rec).queryByText(listening)).not.toBeInTheDocument();
});

test("the player bar shows the line being sung, also when the lines arrive while the take plays", async () => {
  const { routes } = open(held([take("t1", { align: "running" })]));
  const rec = await card();
  fireEvent.click(
    within(rec).getByRole("button", { name: "Aufnahme 1 abspielen" }),
  );
  const now = await bar();
  const audio = FakeAudio.all[0];
  audio.reach(13);
  expect(await within(now).findByText("0:13")).toBeInTheDocument();
  expect(now.querySelector(".now-l")).toBeNull();

  routes["GET /api/songs/s1"] = () => held([heard()]);
  changed();
  expect(
    await within(now).findByText("Gleis sieben, kurz nach elf"),
  ).toBeInTheDocument();
  expect(FakeAudio.all).toHaveLength(1);
  expect(audio.currentTime).toBe(13);
  audio.reach(44);
  expect(await within(now).findByText("Nachtzug nach Chur")).toHaveClass(
    "now-l",
  );
  // Between two lines the row stays, empty.
  audio.reach(60);
  await waitFor(() =>
    expect(now.querySelector(".now-l")).toBeEmptyDOMElement(),
  );
  expect(now).toHaveTextContent("Nachtzug nach Chur, Aufnahme 1");
});

test("Ab hier neu sends the place that plays as the same marker Stelle markieren makes", async () => {
  const { calls } = open(held([heard(), take("t2")]));
  const rec = await card();
  const again = within(rec).getByRole("button", { name: "Ab hier neu" });
  expect(again).toBeDisabled();
  fireEvent.click(
    within(rec).getByRole("button", { name: "Aufnahme 1 abspielen" }),
  );
  const now = await bar();
  const audio = FakeAudio.all[0];
  // From the very start it would be a whole new recording.
  audio.reach(0.6);
  expect(again).toBeDisabled();
  audio.reach(45.6);
  expect(await within(now).findByText("0:45")).toBeInTheDocument();
  expect(again).toBeEnabled();
  // Paused counts as well.
  fireEvent.click(within(rec).getByRole("button", { name: "Pause" }));
  expect(again).toBeEnabled();

  // What Stelle markieren puts into the composer for this place.
  fireEvent.click(
    within(rec).getByRole("button", { name: "Stelle markieren" }),
  );
  const pending = screen.getByRole("button", {
    name: "Aufnahme 1, bei 0:45 entfernen",
  });
  fireEvent.click(again);
  await waitFor(() => expect(said(calls)).toHaveLength(1));
  expect(said(calls)[0]).toEqual({
    text: "Ab hier neu aufnehmen.",
    marks: [
      { kind: "moment", ref: "t1", seconds: 45, label: "Aufnahme 1, bei 0:45" },
    ],
  });
  // The composer keeps what the user was about to say.
  expect(pending).toBeInTheDocument();
  fireEvent.click(screen.getByRole("button", { name: "Senden" }));
  await waitFor(() => expect(said(calls)).toHaveLength(2));
  expect((said(calls)[1] as { marks: unknown }).marks).toEqual(
    (said(calls)[0] as { marks: unknown }).marks,
  );

  // Another take of the card is not the one playing.
  fireEvent.click(
    within(rec).getByRole("button", { name: "1 weitere anhören" }),
  );
  fireEvent.click(within(rec).getByRole("button", { name: /Aufnahme 2/ }));
  expect(again).toBeDisabled();
});

test("a recording made from a place on says from where; one that no longer fits says that instead", async () => {
  const { routes } = open(
    held([take("t4"), take("t5")], { sourceTakeId: "t1", keepSeconds: 45.4 }),
  );
  const rec = await card();
  expect(within(rec).getByText("1 von 2, ab 0:45 neu")).toBeInTheDocument();
  fireEvent.click(
    within(rec).getByRole("button", { name: "1 weitere anhören" }),
  );
  fireEvent.click(within(rec).getByRole("button", { name: /Aufnahme 2/ }));
  expect(within(rec).getByText("2 von 2, ab 0:45 neu")).toBeInTheDocument();

  routes["GET /api/songs/s1"] = () =>
    held([take("t4"), take("t5")], {
      sourceTakeId: "t1",
      keepSeconds: 45.4,
      lyricsId: "l0",
    });
  changed();
  expect(
    await within(rec).findByText("passt nicht mehr zum Text"),
  ).toBeInTheDocument();
  expect(within(rec).queryByText(/ab 0:45 neu/)).not.toBeInTheDocument();
});

test("the card leads with the take the server gave a reason, until the user picks or plays one", async () => {
  const takes = (best: string) =>
    ["t1", "t2", "t3"].map((id) =>
      take(id, { reason: id === best ? "singt den ganzen Text" : "" }),
    );
  const { routes } = open(held(takes("")));
  const rec = await card();
  // No reason yet: the first, as it was made, and nobody calls it the best.
  expect(within(rec).getByText("1 von 3")).toBeInTheDocument();
  expect(within(rec).getByText("Aufnahme 1.")).toBeInTheDocument();
  expect(within(rec).queryByText(/Die beste/)).not.toBeInTheDocument();

  // The server's pick arrives: the card follows, the takes keep their numbers.
  routes["GET /api/songs/s1"] = () => held(takes("t2"));
  changed();
  expect(await within(rec).findByText("2 von 3")).toBeInTheDocument();
  expect(
    within(rec)
      .getByText(/Die beste von 3/)
      .closest("p"),
  ).toHaveTextContent("Die beste von 3: singt den ganzen Text.");
  expect(
    within(rec).getByRole("button", { name: "Aufnahme 2 abspielen" }),
  ).toBeInTheDocument();

  // The user's own choice stays, whatever the server picks afterwards.
  fireEvent.click(
    within(rec).getByRole("button", { name: "2 weitere anhören" }),
  );
  expect([...rec.querySelectorAll(".tk")].map((b) => b.textContent)).toEqual([
    "Aufnahme 13:12",
    "Aufnahme 23:12, singt den ganzen Text",
    "Aufnahme 33:12",
  ]);
  fireEvent.click(within(rec).getByRole("button", { name: /^Aufnahme 1/ }));
  expect(within(rec).getByText("1 von 3")).toBeInTheDocument();
  expect(within(rec).getByText("Aufnahme 1.")).toBeInTheDocument();
  routes["GET /api/songs/s1"] = () => held(takes("t3"));
  changed();
  expect(
    await within(rec).findByRole("button", {
      name: "Aufnahme 33:12, singt den ganzen Text",
    }),
  ).toBeInTheDocument();
  expect(within(rec).getByText("1 von 3")).toBeInTheDocument();
});

test("a take that was started stays the one shown when the server's pick comes late", async () => {
  const { routes } = open(held([take("t1"), take("t2")]));
  const rec = await card();
  fireEvent.click(
    within(rec).getByRole("button", { name: "Aufnahme 1 abspielen" }),
  );
  expect(await bar()).toHaveTextContent("Aufnahme 1");
  routes["GET /api/songs/s1"] = () =>
    held([take("t1"), take("t2", { reason: "singt den ganzen Text" })]);
  changed();
  fireEvent.click(
    within(rec).getByRole("button", { name: "1 weitere anhören" }),
  );
  expect(
    await within(rec).findByRole("button", {
      name: "Aufnahme 23:12, singt den ganzen Text",
    }),
  ).toBeInTheDocument();
  expect(within(rec).getByText("1 von 2")).toBeInTheDocument();
  expect(
    within(rec).getByRole("button", { name: "Pause" }),
  ).toBeInTheDocument();
});
