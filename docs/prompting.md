# Prompting YuE2: what listening tests showed

What one evening of blind listening (2026-12-25) said about how YuE2-3B reads a description and lyrics, and what
follows for the writer's rules in `backend/internal/studio/prompts.go` and for the render flow.

The evidence is thin: one listener, two genre families (hard rock, synthwave), mostly three seeds
per prompt, 180 s takes, stock YuE2-3B on MLX through `acemusic` 0.4.0, score plan off unless noted. Each finding
carries how often it was heard. The renders and the pages with the verdicts live under `songs/`, outside the repo.

## The description decides more than any add-on

The same song, seed and settings went from "guitars sound like MIDI, drums flat" to "direct hit" by rewriting the
description alone. No fine-tune, decoder or sound LoRA tried changed guitar or drums audibly on the same
composition. Before reaching for a model variant, fix the description.

- **Playing techniques beat mood words.** "down-tuned distorted guitars, palm-muted riffs, shredding guitar solo,
  double kick drums" won a blind test of four against captions that added "aggressive, fast, hard-hitting" or
  "pounding drums, fast tempo, aggressive, raw" (1 of 1 "good" against 3 "medium"), and gave 2 "good" and 1
  "medium" on three more seeds.
- **A weak description flattens everything.** The 92-character example caption ("90'rock style deep male vocals
  powerful guitar solos inspired entertaining drums inspiration") was behind every early complaint about the
  model's playing.
- **Name key and tempo.** "darkwave" with a post-punk hint gave 1980s synth pop and new wave three times out of
  three; "dark synthwave in D minor at 112 BPM, purely electronic" hit the wanted sound twice out of three. Three
  takes asked for "around 140 BPM" came out at 140 to 144, takes without a number between 136 and 178 (a
  home-made estimate, not checked against known tempi).
- **Translate the genre word, do not pass it on.** A genre name carries its history (darkwave is 1980s post-punk
  to the model, not "synthwave in a minor key"). Say key, instruments and production instead.
- **Single words colour the whole song.** "a wailing bluesy lead guitar solo" made a hard rock take bluesy from
  the first bar. A word belongs in the description only if the whole song may sound like it.
- **Voices by section are followed in synth genres:** vocoder on the male verses and a natural female voice in the
  choruses came out as written in 3 of 3 takes. In rock the voice was followed loosely ("gritty deep male vocals"
  sang in head voice).

## What the model does not do

- **No distant fusions.** Synthwave with an electric guitar tipped to one side in 9 of 9 takes over three
  rewrites: 1980s rock when the guitar had much of the text, no audible guitar when it was "behind the synths" or
  even "up front in the mix". Neighbouring styles mix well ("outrun synthwave with a French electro house edge",
  "hard rock with a heavy metal edge"). Write one main genre with a colouring, never two equals.
- **No quiet playing detail.** Ghost notes were asked for in description and tags and heard in no take. Loud,
  structural drumming did come with the longer descriptions: kick patterns, tom transitions, tempo and metre
  changes.
- **Crash cymbals rattle.** The model ends near 16 kHz. A crash asked for by name and left exposed in an intro
  sounded bad; another decoder did not help. Heard once, not worth a rule beyond not asking for crashes.
- **Synth genres come out repetitive.** Bass and hi-hat run through, one solo was a single repeated note. Asking
  for a moving arrangement was tried once, on a song that failed for another reason; open.
- **Sampling settings are fixed.** Native YuE2 drops the request's `sampling`; there is no temperature to turn.

## Section tags

- The example's notes and bare tags (`[Verse 1]`) both gave "good" takes; drum notes in every tag gave the one
  "medium" of that test. Notes are followed where they name what enters or who sings; piling instrument detail
  into each tag did not help.

## Against the writer's rules today

| Rule in `prompts.go` | Listening result |
| --- | --- |
| Tempo and key are values, set only when the idea names them or the genre settles them | Set a tempo for every song; set the key whenever the mood depends on it. The worker already writes both into the description for YuE2. |
| Instruments: three or four at most | Kept the instruments few, but the takes that won also named how each is played. Allow a technique per instrument. |
| "A blend works" | Only between neighbours. A distant blend needs one main genre and a colouring. |
| No names of artists | Confirmed as practice: a named artist was translated into bass, snare and voice, and the first try hit 3 of 3. |
| No negatives | Not contradicted; "no guitars" stood in the one caption that hit dark synthwave. Untested either way. |

## Render flow

- **Several seeds, then one long take.** Over four seeds one caption gave two direct hits, one "good" and one
  "medium"; one of the four came out as blues rock with a harmonica. A 180 s take renders in about 53 s on the M5 Max, the favourite at full length in
  about 90 s. Short previews of three or four seeds, the person picks, only the pick is rendered to its end.
- **The long take is the same song, not the same file.** Same caption and seed without the length limit kept the
  composition; the sound was computed anew.
- **Score plan off for rock.** With the plan a lead guitar sounded like a violin, without it less so; hard rock
  was called "rockier" without the plan than with a melody-only plan on 3 of 4 seeds (the full plan was not judged
  in that test). The model's authors measure higher style fidelity without a score. The app sends no plan setting
  today, so YuE2 plans in full. One synth take without the plan was partly out of tune: for synth genres the plan
  may be the better default. Untested.
- **Stock model.** 32 sound steps instead of 16, the Realaudio v9 sound LoRA, a sound adapter alone and the
  VAE-RS x3 v1 decoder made no difference a listener was sure of on the same composition. The fine-tunes and style
  LoRAs were judged with the weak caption and deserve a second hearing before anything is concluded from them.

## Not tested

Score plan on against off for synth genres, other genre families, songs in German, instrumentals, whether a moving
arrangement can be written into a synth song, a second listener.
