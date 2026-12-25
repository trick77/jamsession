# Prompting YuE2: what listening tests showed

What one evening of blind listening (2026-12-25) said about how YuE2-3B reads a description and lyrics, set
against the writer's rules and the render flow.

The evidence is thin: one listener, two genre families (hard rock, synthwave), mostly three seeds per prompt,
180 s takes, stock YuE2-3B on MLX through `acemusic` 0.4.0. Each finding carries how often it was heard. Takes
were rated good, medium or bad. The renders and the pages with the verdicts live under `songs/`, outside the repo.

**All of it was heard with the score plan off** (`yue2_cot: off`) unless noted, and with captions sent to
`acemusic` as written. The app sends no plan setting, so YuE2 plans in full, and the plan stage hands back a
caption of its own. Whether the findings hold with the plan on is not tested; settle that before changing a rule.

## The description decides more than any add-on

The same song, seed and settings went from "guitars sound like MIDI, drums flat" to a take the listener asked for
at full length by rewriting the description alone. No decoder, sound LoRA or step count tried changed guitar or
drums audibly on the same composition. Before reaching for a model variant, fix the description.

- **Playing techniques beat mood words.** "90s hard rock with a heavy metal edge, down-tuned distorted guitars,
  palm-muted riffs, gritty deep male vocals, shredding guitar solo, double kick drums, high energy" won a blind
  test of four on one seed against captions that added "aggressive, fast, hard-hitting" or "pounding drums, fast
  tempo, aggressive, raw" (good against three medium). On three more seeds it gave two good and one medium.
- **A weak description flattens everything.** The 92-character example caption ("90'rock style deep male vocals
  powerful guitar solos inspired entertaining drums inspiration") was behind every early complaint about the
  model's playing.
- **A genre word is read by its history; choose it for that and back it up.** "Darkwave" with a post-punk hint
  gave 1980s synth pop and new wave on 3 of 3 seeds, where the listener meant synthwave in a minor key. "Dark
  synthwave in D minor at 112 BPM, purely electronic, no guitars" hit on 2 of 3. Genre word, key, tempo and
  instrumentation changed together, so which of them did it is open. The caption still opens with a genre, as
  every caption that hit did.
- **A stated tempo is followed.** Three takes asked for "around 140 BPM" came out at 140 to 144, takes without a
  number between 136 and 178 (a home-made estimate, not checked against known tempi). That a stated tempo or key
  makes a take better was not tested on its own.
- **A colouring word may spread; weak.** A caption with "a wailing bluesy lead guitar solo" gave one take of three
  that was called much bluesier. The caption above, with no blues word, also gave blues rock with a harmonica on
  one seed of four, so this may be the seed.
- **Voices by section are followed in synth genres:** vocoder on the male verses and a natural female voice in the
  choruses came out as written in the takes heard. In rock the voice was followed loosely ("gritty deep male
  vocals" sang in head voice).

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

The example's arrangement notes and bare tags (`[Verse 1]`) both gave good takes; drum notes in every tag gave the
one medium of that test of three. Notes were followed where they name what enters or who sings; piling instrument
detail into each tag did not help.

## Against the writer's rules

Not the full list of rules, only those a finding touches. The rules are stated in `captionRules` and `lyricFormat`
(`backend/internal/studio/prompts.go`) and again in `sheetSystem` and `artistSystem` there. Some are enforced in
code, which a prompt change does not reach: `cleanCaption` (`format.go`) removes tempo, key and metre from every
caption and keeps only the tempo as a value, and `style()` (`studio.go`) sends back or cuts a phrase that rules
something out. A key therefore reaches the music model only as the `keyscale` value, which the worker writes back
into the description for YuE2.

| Rule today | Listening result |
| --- | --- |
| Caption opens with a specific genre | Kept. Pick the word for how the model reads it, not for how the person said it. |
| "A blend works" | Only between neighbours. A distant blend needs one main genre and a colouring. |
| Instruments: three or four at most | The takes that won kept them few and named how each is played. Allow a technique per instrument. |
| Mood and how the energy moves; one intensity word at most | Mood words lost to playing techniques in the one blind test. The winning caption had a single one ("high energy"). Worth less room than it has. |
| No numbers for tempo, no key in the caption; values only when the idea names them or the genre settles them | The test captions carried both in the text, which the app turns into values anyway. A stated tempo is kept; that setting one for every song helps is not shown. Key: untested on its own. |
| No names of artists | Confirmed as practice: a named artist was translated into bass, snare and voice, and the first try gave 3 good of 3. |
| No negatives | "No guitars" stood in the caption that hit dark synthwave. Untested either way. |
| Arrangement note of two to four plain items per main section | Held. More detail per tag did not help. |

## Render flow

- **Several seeds, the person picks.** Seeds of one caption differ more than most settings: the caption above
  gave three good takes and one medium over four seeds, one of them blues rock. Offering three or four takes is
  what found the favourites.
- **Previews save little as measured.** A 180 s take rendered in about 53 s on the M5 Max, a full take of about
  four minutes in 80 to 90 s. Three 180 s previews and the pick at full length cost about as much as three full
  takes. Whether a shorter limit keeps the composition, and how fast it is, was not tried.
- **The long take is the same song, not the same file.** Same caption and seed without the length limit kept the
  composition of the 180 s take; the sound was computed anew. A picked take cannot be extended as heard.
- **Score plan off for rock, perhaps.** With the plan a lead guitar sounded like a violin, without it less so;
  hard rock was called "rockier" without the plan than with a melody-only plan on 3 of 4 seeds (the full plan was
  not judged in that test). The model's authors measure higher style fidelity without a score. One synth take
  without the plan was partly out of tune: for synth genres the plan may be the better default.
- **Stock model.** 32 sound steps instead of 16, the Realaudio v9 sound LoRA, a sound adapter alone and the
  VAE-RS x3 v1 decoder made no difference a listener was sure of on the same composition. The fine-tunes and style
  LoRAs were judged with the weak caption and deserve a second hearing before anything is concluded from them.

## Not tested

Every description finding with the score plan on, score plan on against off for synth genres, key or tempo
changed alone, previews shorter than 180 s, other genre families, songs in German, instrumentals, whether a moving
arrangement can be written into a synth song, a second listener.
