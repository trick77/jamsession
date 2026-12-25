"""Lyrics as the music model got them, parsed into sung lines."""

import re
from dataclasses import dataclass

from .text import words

_HEADING = re.compile(r"^\[(.*)\]$")
_PAREN = re.compile(r"\(([^()]*)\)")


@dataclass(frozen=True)
class Line:
    index: int  # 0-based line number in the lyrics text; headings and blank lines count
    text: str
    section: str
    backing: bool
    words: tuple[str, ...]  # folded words of the lead text
    echo: tuple[str, ...] = ()  # folded words with inline "(…)" echoes kept; empty when none


def parse(text: str, language: str = "") -> list[Line]:
    """Sung lines in order. Headings name the section and are not sung; a line wholly in
    parentheses is a backing line; a line without a letter or digit is dropped."""
    lines: list[Line] = []
    section = ""
    for index, raw in enumerate(text.splitlines()):
        raw = raw.strip()
        if not raw:
            continue
        heading = _HEADING.match(raw)
        if heading:
            # "[Verse 1 - Deep Male Vocal]": what follows the dash is a cue for the model.
            section = re.split(r"\s+[-–—:|]\s+", heading.group(1).strip(), maxsplit=1)[0].strip()
            continue
        backing = raw.startswith("(") and raw.endswith(")") and not _PAREN.sub("", raw).strip()
        if backing:
            lead, echo = words(raw, language), []
        else:
            lead = words(_PAREN.sub(" ", raw), language)
            echo = words(raw, language)
            if not lead:  # unbalanced parentheses and the like: take the whole line
                lead = echo
            if echo == lead:
                echo = []
        if not lead:
            continue
        lines.append(Line(index, raw, section, backing, tuple(lead), tuple(echo)))
    return lines
