import "@testing-library/jest-dom/vitest";
import { configure } from "@testing-library/react";
import { afterEach, beforeEach, vi } from "vitest";
import { FakeAudio, FakeEventSource } from "./fakes";

// A wait ends on its event; the limit is only for one that never comes.
configure({ asyncUtilTimeout: 30_000 });

// What jsdom does not have: server-sent events, audio that plays, a page that scrolls.
beforeEach(() => {
  FakeEventSource.all = [];
  FakeAudio.all = [];
  vi.stubGlobal("EventSource", FakeEventSource);
  vi.stubGlobal("Audio", FakeAudio);
  window.scrollTo = vi.fn();
  Element.prototype.scrollIntoView = vi.fn();
  window.history.replaceState(null, "", "/");
  document.documentElement.style.removeProperty("--hue");
});

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});
