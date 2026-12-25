"""Text folding shared by the matcher (fuzzy compare) and the refiner (CTC alphabet)."""

import unicodedata
from difflib import SequenceMatcher

# Whisper writes small numbers as digits ("um 5", "halb 1") where lyrics spell them out.
# Already folded, as `fold` would leave them.
_NUMBERS = {
    "de": "null eins zwei drei vier funf sechs sieben acht neun zehn elf zwolf".split(),
    "en": "zero one two three four five six seven eight nine ten eleven twelve".split(),
}

# Characters NFKD does not decompose into a base letter.
_SPECIAL = {"ß": "ss", "æ": "ae", "œ": "oe", "ø": "o", "đ": "d", "ł": "l", "þ": "th", "ð": "d"}

_APOSTROPHES = "'’‘`´"

# In place of a language code: the transcript finds the language out.
AUTO = "auto"


def base(language: str) -> str:
    """The language of a code without its region or script, lowercase: "pt-BR" is "pt"."""
    return language.replace("_", "-").split("-")[0].strip().lower()


def spoken(language: str, supported) -> str | None:
    """The code the transcript is told to listen for, None when it has to find it out itself:
    for AUTO, and for a code it does not know, which is no reason to give up on the song."""
    code = base(language)
    if code == AUTO or code not in supported:
        return None
    return code


def fold(text: str) -> str:
    """Lowercase, diacritics and ß folded, punctuation to spaces (apostrophes vanish).

    An umlaut folds to its base vowel: lyrics and transcript both carry it, so the matcher
    does not care, and the base vowel is what the aligner's romanised alphabet has.
    """
    out = []
    for ch in text.lower():
        if ch in _APOSTROPHES:
            continue
        if ch in _SPECIAL:
            out.append(_SPECIAL[ch])
            continue
        base = "".join(c for c in unicodedata.normalize("NFKD", ch) if not unicodedata.combining(c))
        out.append(base if base.isalnum() else " ")
    return " ".join("".join(out).split())


def words(text: str, language: str = "") -> list[str]:
    """Folded words; digits up to twelve spelled out in the song's language, left as digits
    in a language without a list here."""
    numbers = _NUMBERS.get(base(language), [])
    out = []
    for w in fold(text).split():
        if w.isdigit() and int(w) < len(numbers):
            w = numbers[int(w)]
        out.append(w)
    return out


def romanise(text: str, language: str = "") -> list[str]:
    """Words in MMS_FA's alphabet (a-z only); a word with nothing left is dropped.

    Latin scripts only: another script folds to nothing and the line is then not refined.
    """
    out = []
    for w in words(text, language):
        w = "".join(c for c in w if "a" <= c <= "z")
        if w:
            out.append(w)
    return out


def similarity(a: str, b: str) -> float:
    """0..1 likeness of two folded strings, spaces ignored ("velo dach" is "velodach")."""
    a, b = a.replace(" ", ""), b.replace(" ", "")
    if not a or not b:
        return 0.0
    return SequenceMatcher(None, a, b, autojunk=False).ratio()
