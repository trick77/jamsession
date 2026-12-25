# align

Start time of every lyric line of a finished recording, for running lyrics and SYLT tags.
Runs natively on the Mac (Apple Silicon: the transcript needs MLX), one process per job.

```sh
uv run --project align python -m align --audio take.mp3 --lyrics lyrics.txt --language de|auto [--model-dir DIR]
uv run --project align pytest
```

`--language` is a code (`de`, `pt-BR`; the region is dropped) or `auto`: Whisper then finds
the language from the first 30 s. A code Whisper does not know is detected as well instead
of failing. The JSON's `language` is the code the tool worked in: given, or detected.

One JSON object on stdout, the log on stderr, exit 0. Unusable input (no audio, no sung line
in the lyrics): one line on stderr, exit 1 (2 for a missing argument). Weights (Whisper
large-v3 for MLX 3.1 GB, MMS_FA 1.2 GB) are fetched on first use into `--model-dir`, default
`~/.cache/jamsession-align`; later runs stay offline.

```json
{"version": 1, "language": "de", "seconds": 120.0, "fidelity": 0.71, "extra": 0.0,
 "lines": [{"index": 3, "text": "Um halb eins schlägt die Klappe zu", "section": "Verse 1", "backing": false,
            "state": "sure", "start": 17.06, "end": 20.12, "score": 0.81, "heard": "um halb eins schlägt die klappe zu"}]}
```

- `index`: 0-based line number in the lyrics file; headings and blank lines count.
- `state`: `sure` (heard, and the start is confirmed), `unsure` (placed, but on weaker
  grounds), `unsung` (no evidence: `start` and `end` are null). Starts strictly increase.
- `score`: for a heard line the mean of its likeness to the heard words and its fit score;
  for a line only the refiner found, the fit score. The verdict is `state`, not `score`.
- `heard`: what the transcript had there, or "".
- `fidelity`: share of the non-backing lines with evidence (heard, or found by the refiner).
- `extra`: share of the heard words that belong to no line.

## How

1. `lyrics.py`: `[Heading - cue]` names the section; a line wholly in parentheses is a
   backing line; `(…)` inside a line is an echo that may or may not be heard.
2. `asr.py`: Whisper large-v3 with word times, in the given or the detected language. The
   lyrics are not given as a prompt.
3. `match.py`: one monotonic alignment of lines against heard words over the whole song. A
   line may match nothing, heard words may match no line; repeats are told apart by order.
4. `ctc.py`: letter probabilities of the whole recording once (MMS_FA), then each heard
   line's letters alone are force-aligned inside its own window, between `*` tokens that
   take whatever else is in the window. A line the transcript missed is tried in the free
   stretch between its placed neighbours and kept only on a good fit.
5. `place.py`: windows, acceptance, states, order repair, fidelity. No ML imports in
   `lyrics`, `text`, `match`, `place`; the tests run on those with hand-made transcripts.

## Measured

Six two-minute takes of two German songs (lead voice, piano; lead voice plus choir), each as
full mix and as htdemucs vocal stem. True onsets were read off the stem's level (50 ms
frames); nobody listened.

- Whisper's time for a line's first word is unreliable: after a break it stretches the word
  backwards (1.2 to 1.4 s, the cap of its own heuristic), so the voice sets in where the
  word *ends*; a choir's first word after an instrumental break it put up to 3.8 s late.
- The fit's start sits on a level onset, also where the fit score is near zero (choir), as
  long as the true onset is inside the window and the fit is clear of the window's lower
  edge. Hence: the transcript says *that* a line is there, the fit says *when*. Of the 90
  lines the six takes got a time for, 88 start within 0.12 s of a rise of the stem's level
  out of a quiet moment (full mix as input; 80 within 0.10 s), the other 2 on a rise out of
  a merely soft moment. That shows each start is an onset, not that it is the right line's:
  for that there is only `heard`.
- Fit scores: own text in its own window 0.4 to 0.9 for a lead voice, 0.01 to 0.3 for a
  choir; a foreign line of the same length in the same window 0.19 at the median, 0.39 at
  the 99th percentile, 0.48 at most. Three foreign lines at once in a 25 s stretch: 0.42
  at the 99th percentile, 0.57 at most (a six-letter line).
- Stem against mix: the same lines get a time, starts differ by 0.06 s at most; states
  differ on 0 to 3 lines per take (stem: 5 more `sure`, 2 fewer, over six takes). The full
  mix is good enough.
- mlx-whisper against faster-whisper (large-v3, int8, CPU): 2 s against 35 s per take, same
  words and word times, and none of the made-up credits at the end.
- Wall time per take: 10 s (3 s transcript, 6 s letter probabilities on CPU, rest imports).

## Known weaknesses

- Choir lines stay `unsure`: their fit score is too low to confirm and Whisper's time is
  off. Their starts were right on these takes all the same.
- On an instrumental, Whisper invents sentences ("Vertraue und glaube…"): `extra` then
  reads 0.6 to 1.0 with `fidelity` near 0, and a made-up sentence can match a line by
  chance (one of 20 on one take, `unsure`).
- Lyrics of another song on a take: 2 of 21 lines still matched by chance (`unsure`).
- A line whose true onset lies more than 5 s before Whisper's first word, or before the
  middle of the previous line's last heard word, is out of the window; it then keeps
  Whisper's time as `unsure`.
- With no heard line at all nothing is fitted: everything is `unsung`.
- Latin scripts only: other scripts fold to nothing, are never matched or fitted.
- Digits are spelled out up to twelve, German and English only; in any other language
  (given or detected) they stay digits and match no spelled-out number.
- `auto` listens to the first 30 s only: a long instrumental intro leaves it guessing, and
  the guess then steers the whole transcript. A known language is better given.
- `end` is rough: the last letter's position or Whisper's last word, cut at the next start.
- Thresholds rest on two songs in one language.
