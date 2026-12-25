import { expect, test, vi } from "vitest";
import { watch, WATCH_RETRY_MS } from "./api";
import { FakeEventSource } from "./test/fakes";

test("watch asks to read again on every open, the first included, and on every change", () => {
  const onChanged = vi.fn();
  const stop = watch("s1", onChanged);
  expect(FakeEventSource.all.map((s) => s.url)).toEqual([
    "/api/songs/s1/events",
  ]);
  const source = FakeEventSource.all[0];
  expect(onChanged).not.toHaveBeenCalled();
  source.emit("open");
  expect(onChanged).toHaveBeenCalledTimes(1);
  source.emit("changed");
  expect(onChanged).toHaveBeenCalledTimes(2);
  // A network error: the browser connects again by itself, on the same stream.
  source.emit("error");
  expect(source.readyState).toBe(FakeEventSource.CONNECTING);
  source.emit("open");
  expect(onChanged).toHaveBeenCalledTimes(3);
  expect(FakeEventSource.all).toHaveLength(1);
  expect(source.closed).toBe(false);
  stop();
  expect(source.closed).toBe(true);
});

test("watch opens a stream again that the browser closed, and none once stopped", () => {
  vi.useFakeTimers();
  try {
    const onChanged = vi.fn();
    const stop = watch("s1", onChanged);
    FakeEventSource.all[0].emit("open");
    // The browser still tries by itself: nothing to open.
    FakeEventSource.all[0].emit("error");
    vi.advanceTimersByTime(WATCH_RETRY_MS);
    expect(FakeEventSource.all).toHaveLength(1);

    FakeEventSource.all[0].drop();
    vi.advanceTimersByTime(WATCH_RETRY_MS - 1);
    expect(FakeEventSource.all).toHaveLength(1);
    vi.advanceTimersByTime(1);
    expect(FakeEventSource.all).toHaveLength(2);
    const second = FakeEventSource.all[1];
    expect(second.url).toBe("/api/songs/s1/events");
    // What was missed while the stream was down is read once it stands again.
    second.emit("open");
    expect(onChanged).toHaveBeenCalledTimes(2);
    second.emit("changed");
    expect(onChanged).toHaveBeenCalledTimes(3);

    // Closed again and again: one new stream each time.
    second.drop();
    vi.advanceTimersByTime(WATCH_RETRY_MS);
    expect(FakeEventSource.all).toHaveLength(3);

    // Stopped while the next one is due: it is never opened.
    FakeEventSource.all[2].drop();
    stop();
    vi.advanceTimersByTime(WATCH_RETRY_MS * 2);
    expect(FakeEventSource.all).toHaveLength(3);
    expect(FakeEventSource.all[2].closed).toBe(true);
    // An error that arrives after the stop opens nothing either.
    FakeEventSource.all[2].drop();
    vi.advanceTimersByTime(WATCH_RETRY_MS * 2);
    expect(FakeEventSource.all).toHaveLength(3);
  } finally {
    vi.useRealTimers();
  }
});
