"""Times and states of the lines, from the matcher's runs and the refiner's fits.

No ML in here: the transcript arrives as heard words, the refiner as an object that fits
given words into a given stretch of the recording.

What the constants rest on: six two-minute takes of two German songs, each as full mix and
as htdemucs vocal stem, the true onsets read off the stem's level (README, "Measured").
"""

import logging
from dataclasses import dataclass
from typing import Protocol

from .lyrics import Line, parse
from .match import Span, match_lines
from .text import romanise, words

log = logging.getLogger("align")

# How far before and after the heard words the refiner searches. Before is the long side:
# Whisper puts a choir's first word up to 3.8 s late after an instrumental break; a lead
# voice's first word it stretches backwards instead, which the window covers anyway.
PAD_BEFORE = 5.0
PAD_AFTER = 2.0
# A fit glued to the window's lower edge says the line lies before the window, not where.
EDGE = 0.15
# See `resume`.
LEADING = 4
LONELY = 1.0
# Fit score from which a fit is believed on its own: a line's own text in its own window
# mostly scores 0.4 to 0.9; a foreign line of the same length in the same window 0.19 at
# the median, 0.39 at the 99th percentile, 0.48 at most.
FIT_OK = 0.4
# A weaker fit is believed as well when it starts where the line's first heard word starts
# or ends: Whisper stretches a first word after a break backwards, up to 1.4 s, so the voice
# sets in at that word's end.
AGREE = 0.25
# A line the transcript missed has only the fit to speak for it, so it must fit better:
# three foreign lines fitted at once into 25 s reach 0.42 (99th percentile), short ones 0.57.
RESCUE_OK = 0.55
RESCUE_SHORT_OK = 0.7
SHORT = 10  # letters
# Likeness of line and heard words from which the transcript counts as good evidence.
SURE_SIMILARITY = 0.7
# A fit this good vouches for a line the transcript heard with other words.
STRONG_FIT = 0.7
# Starts closer than this collide once rounded to hundredths.
STEP = 0.02


@dataclass(frozen=True)
class Heard:
    text: str
    start: float
    end: float


@dataclass(frozen=True)
class Fit:
    start: float  # onset of the first letter
    end: float  # end of the last letter
    score: float  # 0..1, how well the letters sit there
    resume: float | None = None  # see `resume`


class Refiner(Protocol):
    def locate(self, texts: list[list[str]], lo: float, hi: float) -> list[Fit | None]:
        """Fit each text, in order, somewhere inside lo..hi seconds; None where it cannot."""


@dataclass
class Slot:
    line: Line
    span: Span | None = None
    anchor: tuple[float, float] | None = None  # the transcript's first word start, last word end
    first: tuple[float, float] | None = None  # the first heard word alone
    fit: Fit | None = None
    start: float | None = None
    end: float | None = None
    evidence: str = ""  # "heard": the transcript has it; "fit": only the refiner found it
    refined: bool = False  # the start is the fit's
    confirmed: bool = False  # and the fit is good, or the transcript agrees with it
    moved: bool = False  # start replaced by the repair

    @property
    def similarity(self) -> float:
        return self.span.similarity if self.span else 0.0

    @property
    def score(self) -> float:
        if not self.evidence:
            return 0.0
        fit = self.fit.score if self.fit else 0.0
        if self.evidence == "fit":
            return fit
        # Heard: the fit says how well the letters sit, the likeness how far the transcript
        # agrees; either one alone can be low on a line that is fine.
        return (fit + self.similarity) / 2

    @property
    def state(self) -> str:
        if not self.evidence or self.start is None:
            return "unsung"
        if self.moved or not self.confirmed or self.evidence != "heard":
            return "unsure"
        if self.similarity >= SURE_SIMILARITY or self.fit.score >= STRONG_FIT:
            return "sure"
        return "unsure"


def agrees(start: float, first: tuple[float, float]) -> bool:
    """Does a fit start where the transcript's first word of the line starts or ends?"""
    return min(abs(start - first[0]), abs(start - first[1])) <= AGREE


def window(anchor: tuple[float, float], before: float | None, after: float | None,
           seconds: float) -> tuple[float, float]:
    """Where a heard line is searched: around its own words, never past the middle of the
    neighbours' nearest words, so a repeated word of the line next door is out of reach."""
    lo = max(0.0, anchor[0] - PAD_BEFORE)
    hi = min(seconds, anchor[1] + PAD_AFTER)
    if before is not None:
        lo = max(lo, min(before, anchor[0]))
    if after is not None:
        hi = min(hi, max(after, anchor[1]))
    return lo, hi


def inside(fit: Fit | None, lo: float) -> bool:
    """Is the fit clear of the window's lower edge? The recording's start is no edge.

    Only the lower edge tells: a line's last letters are often dragged to the upper one
    (a held note, a choir) while its start is right.
    """
    return fit is not None and (lo <= 0.0 or fit.start - lo >= EDGE)


def resume(letters: list[tuple[float, float]]) -> float | None:
    """Where a fitted line goes on after a lonely head, given each letter's (start, end).

    Forced alignment may park the first letters on a like sound of the line before (the "d"
    of "Dein" on the "d" of "dir") when silence lies between. Letters among the first
    LEADING that sit more than LONELY seconds before the next one are such a head; None
    when there is none. A slow choir spreads letters as far, so this only counts once the
    head is glued to the window's edge (see `solve`).
    """
    first = 0
    for k in range(min(LEADING, len(letters) - 1)):
        if letters[k + 1][0] - letters[k][1] > LONELY:
            first = k + 1
    return letters[first][0] if first else None


def increasing(starts: list[float], weights: list[float]) -> list[bool]:
    """The heaviest strictly increasing selection of starts: True for what stays."""
    n = len(starts)
    best = list(weights)
    prev = [-1] * n
    for i in range(n):
        for j in range(i):
            if starts[j] + STEP <= starts[i] and best[j] + weights[i] > best[i]:
                best[i] = best[j] + weights[i]
                prev[i] = j
    keep = [False] * n
    if n:
        i = max(range(n), key=lambda k: best[k])
        while i >= 0:
            keep[i] = True
            i = prev[i]
    return keep


def repair(slots: list[Slot], seconds: float) -> None:
    """Make the starts strictly increasing. What breaks the order loses its start: it falls
    back to the transcript's time if that fits, else it is spread between its neighbours."""
    timed = [s for s in slots if s.start is not None]
    weights = [(3.0 if s.confirmed else 2.0 if s.refined else 1.0 if s.evidence == "heard" else 0.5) + s.score
               for s in timed]
    keep = increasing([s.start for s in timed], weights)
    i = 0
    floor = -STEP  # last start already settled
    while i < len(timed):
        if keep[i]:
            floor = timed[i].start
            i += 1
            continue
        j = i
        while j < len(timed) and not keep[j]:
            j += 1
        ceiling = timed[j].start if j < len(timed) else seconds
        run = timed[i:j]
        for k, slot in enumerate(run):
            left = len(run) - k
            length = slot.end - slot.start
            slot.moved = True
            if slot.refined and slot.anchor and floor + STEP <= slot.anchor[0] <= ceiling - STEP * left:
                slot.start = slot.anchor[0]
            elif ceiling - floor >= STEP * (left + 1):
                slot.start = floor + (ceiling - floor) / (left + 1)
            else:
                # No room between the neighbours: nothing honest to say about this line.
                slot.start = slot.end = None
                slot.evidence = ""
                log.info("line %d broke the order and has no room, dropped", slot.line.index)
                continue
            slot.refined = slot.confirmed = False
            slot.end = slot.start + max(length, 0.0)
            log.info("line %d broke the order, moved to %.2f", slot.line.index, slot.start)
            floor = slot.start
        i = j
    timed = [s for s in timed if s.start is not None]
    for slot, after in zip(timed, timed[1:] + [None]):
        limit = after.start if after else seconds
        slot.end = max(slot.start, min(slot.end, limit))


def _show(fit: Fit | None) -> str:
    return f"{fit.start:.2f}..{fit.end:.2f} score {fit.score:.2f}" if fit else "none"


def solve(lyrics: str, language: str, heard: list[Heard], refiner: Refiner | None,
          seconds: float) -> tuple[list[Slot], list[tuple[Heard, str]]]:
    """Every line with its evidence and time, and the heard words they were matched on."""
    lines = parse(lyrics, language)
    if not lines:
        raise ValueError("lyrics hold no sung line")
    # A heard "word" may fold to nothing (a lone dash) or to two ("halb-eins"): one entry
    # per heard word, letters joined, the empty ones dropped. A word without duration is
    # Whisper making up a credit line at the very end of the audio.
    tokens = [(h, "".join(words(h.text, language))) for h in heard if h.end > h.start]
    tokens = [t for t in tokens if t[1]]
    spans = match_lines(lines, [t[1] for t in tokens])
    slots = [Slot(line, span) for line, span in zip(lines, spans)]

    # Each heard line on its own: its text alone, in its own window.
    matched = [s for s in slots if s.span]
    for k, slot in enumerate(matched):
        first, last = tokens[slot.span.first][0], tokens[slot.span.last - 1][0]
        slot.anchor = (first.start, max(first.start, last.end))
        slot.first = (first.start, first.end)
        slot.evidence = "heard"
        slot.start, slot.end = slot.anchor
        if refiner is None:
            continue
        before = after = None
        if k:
            w = tokens[matched[k - 1].span.last - 1][0]
            before = (w.start + w.end) / 2
        if k + 1 < len(matched):
            w = tokens[matched[k + 1].span.first][0]
            after = (w.start + w.end) / 2
        lo, hi = window(slot.anchor, before, after, seconds)
        text = romanise(" ".join(slot.line.words))
        slot.fit = refiner.locate([text], lo, hi)[0] if text else None
        # The transcript says the line is in this window; where in it, the fit knows better:
        # checked against the vocal stem's level, a fit clear of the edges began on the true
        # onset also at scores near zero (choirs), Whisper's first word on one line in three.
        begin = None
        if inside(slot.fit, lo):
            begin = slot.fit.start
        elif slot.fit:
            begin = slot.fit.resume
        if begin is not None:
            slot.refined = True
            slot.confirmed = slot.fit.score >= FIT_OK or agrees(begin, slot.first)
            slot.start = begin
            slot.end = max(slot.fit.end, min(slot.anchor[1], hi))
        log.info("line %d heard %.2f at %.2f..%.2f, window %.2f..%.2f, fit %s%s", slot.line.index,
                 slot.similarity, *slot.anchor, lo, hi, _show(slot.fit),
                 "" if slot.confirmed else " (unconfirmed)" if slot.refined else " (not used)")

    # One more chance for what the transcript missed, in the free stretch between the placed
    # neighbours. Lines missing side by side share the stretch and are fitted in order, each
    # judged by its own score. With no heard line at all there is no stretch to trust.
    if refiner is not None and matched:
        i = 0
        while i < len(slots):
            if slots[i].span:
                i += 1
                continue
            j = i
            while j < len(slots) and not slots[j].span:
                j += 1
            lo = 0.0
            if i:
                prev = slots[i - 1]
                lo = prev.fit.end if prev.refined else prev.end
            hi = slots[j].start if j < len(slots) else seconds
            group = [(s, romanise(" ".join(s.line.words))) for s in slots[i:j]]
            group = [g for g in group if g[1]]
            if group and hi > lo:
                fits = refiner.locate([g[1] for g in group], lo, hi)
                for (slot, text), fit in zip(group, fits):
                    slot.fit = fit
                    need = RESCUE_SHORT_OK if len("".join(text)) < SHORT else RESCUE_OK
                    if fit and fit.score >= need and inside(fit, lo):
                        slot.evidence = "fit"
                        slot.start, slot.end = fit.start, fit.end
                    log.info("line %d not heard, free %.2f..%.2f, fit %s%s", slot.line.index, lo, hi,
                             _show(fit), "" if slot.evidence else " (not used)")
            i = j

    repair(slots, seconds)
    return slots, tokens


def _spoken(word: str) -> str:
    return word.strip().strip(".,;:!?\"'()[]…-–—«»„“”").lower()


def align(lyrics: str, language: str, heard: list[Heard], refiner: Refiner | None,
          seconds: float) -> dict:
    """The result object of the contract. `refiner` None: transcript times only."""
    slots, tokens = solve(lyrics, language, heard, refiner, seconds)

    # Heard words belong to the line that matched them, or to the line sung at that moment.
    owned = [False] * len(tokens)
    said: dict[int, list[str]] = {}
    for slot in slots:
        if slot.span:
            for k in range(slot.span.first, slot.span.last):
                owned[k] = True
            said[slot.line.index] = [_spoken(tokens[k][0].text) for k in range(slot.span.first, slot.span.last)]
    for slot in slots:
        if slot.start is None:
            continue
        for k, (h, _) in enumerate(tokens):
            if not owned[k] and slot.start <= (h.start + h.end) / 2 < slot.end:
                owned[k] = True
                if not slot.span:
                    said.setdefault(slot.line.index, []).append(_spoken(h.text))

    # Fidelity counts evidence, not states: a line heard but moved by the repair was sung.
    lead = [s for s in slots if not s.line.backing] or slots
    out = []
    for slot in slots:
        state = slot.state
        out.append({
            "index": slot.line.index,
            "text": slot.line.text,
            "section": slot.line.section,
            "backing": slot.line.backing,
            "state": state,
            "start": None if state == "unsung" else round(slot.start, 2),
            "end": None if state == "unsung" else round(slot.end, 2),
            "score": 0.0 if state == "unsung" else round(slot.score, 2),
            "heard": " ".join(w for w in said.get(slot.line.index, []) if w),
        })
    return {
        "version": 1,
        "language": language,
        "seconds": round(seconds, 2),
        "fidelity": round(sum(1 for s in lead if s.evidence) / len(lead), 2),
        "extra": round(owned.count(False) / len(owned), 2) if owned else 0.0,
        "lines": out,
    }
