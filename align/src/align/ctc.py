"""The refiner: CTC forced alignment of a line's letters inside a stretch of the recording."""

import logging
import math
from pathlib import Path

import numpy as np
import torch
import torchaudio.functional as F
from torchaudio.pipelines import MMS_FA

from .place import Fit, resume

log = logging.getLogger("align")

# wav2vec2 attends over its whole input and memory grows with length (about 1.4 GB per
# 100 s), so the recording goes through in pieces. The margin is context only; its frames
# are thrown away.
CHUNK = 30.0
MARGIN = 2.0


class CTCRefiner:
    """Letter probabilities of the whole recording, computed once; every `locate` is then a
    cheap alignment over a slice of them."""

    def __init__(self, audio: np.ndarray, model_dir: Path):
        rate = MMS_FA.sample_rate
        # with_star adds a column that matches any sound at no cost: put around a line, it
        # takes whatever else is in the window, so the line need not fill it.
        model = MMS_FA.get_model(with_star=True, dl_kwargs={"model_dir": str(model_dir / "mms_fa")})
        model.eval()
        self.letters = MMS_FA.get_dict(star="*")
        self.star = self.letters["*"]
        pieces = []
        size, margin = int(CHUNK * rate), int(MARGIN * rate)
        hop = 320  # samples per frame, fixed by the model's convolutions
        with torch.inference_mode():
            for at in range(0, len(audio), size):
                lo, hi = max(0, at - margin), min(len(audio), at + size + margin)
                if hi - lo < 400:  # shorter than one frame's receptive field
                    break
                out, _ = model(torch.from_numpy(audio[lo:hi]).unsqueeze(0))
                skip = (at - lo) // hop
                want = math.ceil((min(len(audio), at + size) - at) / hop)
                pieces.append(out[0, skip:skip + want])
        self.frames = torch.cat(pieces) if pieces else torch.zeros((0, len(self.letters)))
        self.step = hop / rate

    def locate(self, texts: list[list[str]], lo: float, hi: float) -> list[Fit | None]:
        first = max(0, int(lo / self.step))
        last = min(len(self.frames), math.ceil(hi / self.step))
        targets = [self.star]
        owner = [-1]
        for k, text in enumerate(texts):
            for ch in "".join(text):
                targets.append(self.letters[ch])
                owner.append(k)
            targets.append(self.star)
            owner.append(-1)
        # CTC needs a frame per letter and a blank between equal neighbours.
        need = len(targets) + sum(1 for a, b in zip(targets, targets[1:]) if a == b)
        if last - first < need:
            return [None] * len(texts)
        path, scores = F.forced_align(self.frames[first:last].unsqueeze(0), torch.tensor([targets]), blank=0)
        path, scores = path[0].tolist(), scores[0].exp().tolist()

        # Walk the frames: each run of one letter is the next target; blanks lie between.
        runs = []  # (first frame, frame after, mean probability)
        t = 0
        while t < len(path):
            if path[t] == 0:
                t += 1
                continue
            u = t
            while u < len(path) and path[u] == path[t]:
                u += 1
            runs.append((t, u, sum(scores[t:u]) / (u - t)))
            t = u
        if len(runs) != len(targets):
            log.warning("forced alignment returned %d runs for %d targets", len(runs), len(targets))
            return [None] * len(texts)
        fits: list[Fit | None] = []
        for k in range(len(texts)):
            mine = [r for r, o in zip(runs, owner) if o == k]
            if not mine:
                fits.append(None)
                continue
            letters = [((first + r[0]) * self.step, (first + r[1]) * self.step) for r in mine]
            fits.append(Fit(letters[0][0], letters[-1][1], sum(r[2] for r in mine) / len(mine), resume(letters)))
        return fits
