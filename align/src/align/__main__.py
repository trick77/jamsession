"""python -m align --audio <file> --lyrics <file.txt> --language de|auto [--model-dir <dir>]"""

import argparse
import json
import logging
import os
import sys
import time
from pathlib import Path

# `python -m` puts the working directory first on the import path. Run from the repo root,
# its folders then pass for packages: the gate's `coverage/` shadowed the real `coverage`
# and numba (under mlx-whisper) died on it.
sys.path[:] = [p for p in sys.path if p not in ("", os.getcwd())]


class _Parser(argparse.ArgumentParser):
    def error(self, message):  # one line, no usage block
        sys.stderr.write(f"align: {message}\n")
        sys.exit(2)


def run(args) -> dict:
    lyrics = Path(args.lyrics).read_text(encoding="utf-8")
    from .lyrics import parse

    # Whether a line is sung does not hang on the language, which "auto" only finds later.
    if not parse(lyrics):
        raise ValueError("lyrics hold no sung line")
    if not Path(args.audio).is_file():
        raise ValueError(f"no audio file at {args.audio}")

    # The models come in only now: bad input above fails before their import.
    from . import asr
    from .ctc import CTCRefiner
    from .place import align

    log = logging.getLogger("align")
    model_dir = Path(args.model_dir).expanduser()
    model_dir.mkdir(parents=True, exist_ok=True)
    try:
        audio = asr.load(args.audio)
    except Exception as err:
        raise ValueError(f"cannot read audio from {args.audio}: {err}") from err
    seconds = len(audio) / asr.RATE
    if seconds < 1:
        raise ValueError(f"no audio in {args.audio}")
    started = time.monotonic()
    # From here on the language is the one the transcript worked in: given, or detected.
    heard, language = asr.transcribe(audio, args.language, model_dir)
    log.info("transcript: %d words in %.1fs", len(heard), time.monotonic() - started)
    started = time.monotonic()
    refiner = CTCRefiner(audio, model_dir)
    log.info("letter probabilities in %.1fs", time.monotonic() - started)
    return align(lyrics, language, heard, refiner, seconds)


def main() -> int:
    parser = _Parser(prog="align", description="Start time of every lyric line of a recording.")
    parser.add_argument("--audio", required=True)
    parser.add_argument("--lyrics", required=True)
    parser.add_argument("--language", required=True)
    parser.add_argument("--model-dir", default="~/.cache/jamsession-align")
    args = parser.parse_args()

    # Our own progress at INFO; the libraries (one line per HTTP request while downloading) quiet.
    logging.basicConfig(stream=sys.stderr, level=logging.WARNING, format="%(message)s")
    logging.getLogger("align").setLevel(logging.INFO)
    # stdout carries the one JSON object and nothing else: whatever a library prints while
    # loading or downloading goes to stderr.
    out = os.dup(1)
    os.dup2(2, 1)
    try:
        result = run(args)
    except Exception as err:
        sys.stderr.write(f"align: {' '.join(str(err).split()) or type(err).__name__}\n")
        return 1
    sys.stdout.flush()
    with os.fdopen(out, "w", encoding="utf-8") as real:
        json.dump(result, real, ensure_ascii=False)
        real.write("\n")
    return 0


if __name__ == "__main__":
    sys.exit(main())
