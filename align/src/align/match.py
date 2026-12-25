"""Which heard words belong to which lyric line: one monotonic alignment over the song.

Every line picks a contiguous run of heard words or nothing, runs keep the lines' order,
and heard words may stay unused. The whole song is solved at once, so a chorus repeated
three times is told apart by what stands between the repeats, never by the nearest lookalike;
a line that is not there costs nothing and so cannot push its neighbours off their words.
"""

from dataclasses import dataclass
from difflib import SequenceMatcher

from .lyrics import Line

# Below this likeness a run of heard words is no evidence for a line.
MIN_SIMILARITY = 0.55
# A match is worth the square of its likeness above this floor, per letter of the line.
# Squared, so that one line heard whole beats two lines heard in halves: three "es schneit"
# for the lines "Es schneit, es schneit" and "Es schneit" go 2 + 1, not 1.5 + 1.5.
FLOOR = 0.35
# A run may be this much shorter or longer than the line, in letters.
SHORTEST, LONGEST = 0.45, 1.7
ECHO = 1.02


@dataclass(frozen=True)
class Span:
    first: int  # index of the first heard word
    last: int  # index after the last one
    similarity: float


def _ratio(matcher: SequenceMatcher, run: str) -> float:
    matcher.set_seq1(run)
    if matcher.real_quick_ratio() < MIN_SIMILARITY or matcher.quick_ratio() < MIN_SIMILARITY:
        return 0.0
    return matcher.ratio()


def _candidates(line: Line, heard: list[str], lengths: list[int]) -> list[tuple[int, int, float, float]]:
    """Every run of heard words that could be this line: (first, last, similarity, bonus)."""
    targets = ["".join(line.words)]
    if line.echo:
        targets.append("".join(line.echo))
    # seq2 is the one SequenceMatcher indexes once and keeps.
    matchers = [SequenceMatcher(None, "", t, autojunk=False) for t in targets]
    low = SHORTEST * len(targets[0])
    high = LONGEST * len(targets[-1])
    out = []
    for first in range(len(heard)):
        size = 0
        for last in range(first + 1, len(heard) + 1):
            size += lengths[last - 1]
            if size > high and last > first + 1:
                break
            if size < low:
                continue
            run = "".join(heard[first:last])
            sims = [_ratio(m, run) for m in matchers]
            sim = max(sims)
            if sim >= MIN_SIMILARITY:
                # Heard with its echo, the line takes the echo's words too: a hair more
                # worth than the same likeness without them.
                out.append((first, last, sim, ECHO if sims[-1] == sim and len(sims) > 1 else 1.0))
    return out


def match_lines(lines: list[Line], heard: list[str]) -> list[Span | None]:
    """The best run of heard words for each line, or None. `heard` holds folded words."""
    n, m = len(lines), len(heard)
    lengths = [len(w) for w in heard]
    cache: dict[tuple, list] = {}
    by_end: list[dict[int, list[tuple[int, float, float]]]] = []
    for line in lines:
        key = (line.words, line.echo)
        if key not in cache:
            cache[key] = _candidates(line, heard, lengths)
        weight = len("".join(line.words))
        ends: dict[int, list[tuple[int, float, float]]] = {}
        for first, last, sim, bonus in cache[key]:
            ends.setdefault(last, []).append((first, sim, (sim - FLOOR) ** 2 / (1 - FLOOR) * weight * bonus))
        by_end.append(ends)

    # value[i][j]: best total for the first i lines within the first j heard words.
    value = [[0.0] * (m + 1) for _ in range(n + 1)]
    for i in range(1, n + 1):
        row, above, ends = value[i], value[i - 1], by_end[i - 1]
        for j in range(m + 1):
            best = above[j]
            if j and row[j - 1] > best:
                best = row[j - 1]
            for first, _, gain in ends.get(j, ()):
                if above[first] + gain > best:
                    best = above[first] + gain
            row[j] = best

    spans: list[Span | None] = [None] * n
    i, j = n, m
    eps = 1e-9
    while i > 0:
        # Equal totals settle on the earliest words and the earliest lines: a recording cut
        # short sang the first chorus, not the last. So first leave the word unused, then
        # the line unmatched, and only then take a run.
        if j and value[i][j - 1] >= value[i][j] - eps:
            j -= 1
            continue
        if value[i - 1][j] < value[i][j] - eps:
            chosen = None
            for first, sim, gain in by_end[i - 1].get(j, ()):
                if value[i - 1][first] + gain >= value[i][j] - eps and (chosen is None or sim > chosen[1]):
                    chosen = (first, sim)
            spans[i - 1] = Span(chosen[0], j, chosen[1])
            j = chosen[0]
        i -= 1
    return spans
