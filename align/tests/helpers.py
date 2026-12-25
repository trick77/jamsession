"""Hand-made transcripts and a refiner that knows where the lines really are."""

from align.place import Fit, Heard
from align.text import romanise


def say(text: str, at: float, pace: float = 0.4) -> list[Heard]:
    """`text` as heard words, one every `pace` seconds from `at`."""
    return [Heard(w, at + k * pace, at + (k + 1) * pace) for k, w in enumerate(text.split())]


class FakeRefiner:
    """`truth` lists (text, start, end, score) in song order. A text asked for where it is
    not sung comes back with a poor score at the window's start, as forced alignment does."""

    def __init__(self, truth=()):
        self.truth = [(tuple(romanise(t)), s, e, score) for t, s, e, score in truth]
        self.calls = []

    def locate(self, texts, lo, hi):
        self.calls.append((texts, lo, hi))
        fits, at = [], lo
        for text in texts:
            hit = next((t for t in self.truth if t[0] == tuple(text) and at <= t[1] and t[2] <= hi), None)
            if hit:
                fits.append(Fit(hit[1], hit[2], hit[3]))
                at = hit[2]
            else:
                fits.append(Fit(at, min(hi, at + 0.1), 0.1))
        return fits


class NoRefiner:
    def locate(self, texts, lo, hi):
        raise AssertionError("refiner must not be asked")


def by_index(result):
    return {line["index"]: line for line in result["lines"]}


def starts(result):
    return [line["start"] for line in result["lines"] if line["start"] is not None]
