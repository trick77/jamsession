"""The transcript: what Whisper hears in the recording, word by word."""

import logging
from pathlib import Path

import av
import numpy as np

from .place import Heard
from .text import AUTO, base, spoken

log = logging.getLogger("align")

RATE = 16000
# large-v3 for MLX: on the Mac's GPU a two-minute take takes 2 s, against 35 s for
# faster-whisper (int8, CPU), with the same words and word times.
MODEL = "mlx-community/whisper-large-v3-mlx"
MODEL_FILES = ("config.json", "weights.npz")


def load(path: str) -> np.ndarray:
    """The recording as 16 kHz mono float32, whatever the file format."""
    resampler = av.AudioResampler(format="flt", layout="mono", rate=RATE)
    chunks = []
    with av.open(path, mode="r") as container:
        for frame in container.decode(audio=0):
            chunks.extend(out.to_ndarray().reshape(-1) for out in resampler.resample(frame))
        chunks.extend(out.to_ndarray().reshape(-1) for out in resampler.resample(None))
    if not chunks:
        return np.zeros(0, dtype=np.float32)
    return np.concatenate(chunks).astype(np.float32, copy=False)


def _model(model_dir: Path) -> str:
    """The model's folder below model_dir, downloaded once; later runs stay offline."""
    target = model_dir / MODEL.split("/")[1]
    if not all((target / name).is_file() for name in MODEL_FILES):
        from huggingface_hub import snapshot_download

        log.info("downloading %s to %s", MODEL, target)
        snapshot_download(MODEL, local_dir=target, allow_patterns=list(MODEL_FILES))
    return str(target)


def transcribe(audio: np.ndarray, language: str, model_dir: Path) -> tuple[list[Heard], str]:
    """The heard words and the code of the language they were heard in: the one asked for,
    or the one Whisper found (from the first 30 s) when asked for "auto" or for a code it
    does not know."""
    import mlx_whisper
    from mlx_whisper.tokenizer import LANGUAGES

    told = spoken(language, LANGUAGES)
    if told is None and base(language) != AUTO:
        log.info("language %s unknown to the transcript: detecting", language)
    result = mlx_whisper.transcribe(
        audio,
        path_or_hf_repo=_model(model_dir),
        language=told,
        word_timestamps=True,
        # The lyrics are deliberately not given as a prompt: the transcript is the witness
        # for what was sung and must not be led.
        condition_on_previous_text=False,  # a repeated chorus otherwise sends it into a loop
        verbose=None,
    )
    found = told or base(str(result.get("language") or ""))
    if told is None:
        log.info("language detected: %s", found or "none")
    heard = []
    for segment in result["segments"]:
        log.info("heard %.2f..%.2f %s", segment["start"], segment["end"], segment["text"].strip())
        for word in segment.get("words", []):
            heard.append(Heard(word["word"].strip(), float(word["start"]), float(word["end"])))
    return heard, found
