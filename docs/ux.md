# UX

The rules every screen follows. Visual direction: `mockups/chat-e.html`; the whole flow: `mockups/flow.html`.

Audience: people who want good, finished songs from AI and have never opened a music program. The test for any
feature: does someone manage who cannot name a tempo or a key? If not, it is automated or sits behind "Details".

## One idea

**Every thing has a conversation.** A song, an album and an artist are used the same way: say what you want; what the
app makes appears as a card in the thread. No forms, no tabs, no dialogs, no sidebar.

## Places

- **Start**: one field ("What is it about?"), below it the library as covers, artist → album → song.
- **Song**: the thread.
- **Artist**: a readable profile and the artist's albums.
- The player bar sits at the bottom of all three.

## A song in three stages

1. **Begin**: what it is about and how it should sound. Nothing else is asked.
2. **Write and record**: lyrics, style, recordings, refined in conversation. The title is a working title.
3. **Finish**: what makes a song a finished piece comes last and only when the person says so ("Finish the song",
   offered once a recording is done): the final title, the artist, the album, the cover, the download. A cover made
   earlier would spell a title that still changes.

## Where a song stands

A thread produces many versions. What counts stands at the top of the song: title, lyrics, style, cover, take.
A card either carries "Current" or offers one main action, "Use this". Tapping a part of it jumps to its card. Older
versions stay where they were made.

## Cards

One family, one anatomy: what it is, the content, one main action, at most two secondary ones, "Details".

| Card | Holds |
|---|---|
| Lyrics | lyrics, by section; a line can be tapped |
| Style | how the song sounds, as sentences |
| Names | suggestions for title, album or artist as chips |
| Cover | image variants in a strip |
| Recording | a take: play, running lyrics, why it was picked, rating |
| Reference | how a named artist, song or genre sounds, where that comes from, "Search the web" |
| Tune | a recording the song follows: its name, length and feel in plain words; "Record without it", under "Details" sung higher or lower. Nothing heard in it: "Pick another recording", the reason is a Note |
| Progress | work in progress, in plain words |
| Note | a problem and one proposed fix |

## References

How a named artist, song or genre sounds is written down once and kept for every song; a song's words likewise,
once they were looked up. Asked for again, in whatever spelling, the kept reference answers: no model, no search.

- **The sound** is written from what the model knows. Whether that is good enough is the person's call: the card
  says where it comes from ("From what the model knows", "A guess", or the pages read) and offers "Search the web".
  The web is never searched for a sound unasked.
- **The words of a song that exists** are never taken from a model's memory: they are searched on the web, once per
  song, and copied from the page.
- "Pin" puts a reference on Start for the next song.

## Behaviour

- **Hear first, then refine.** One sentence is enough: the app writes a working title, lyrics and style, shows them
  and records at once. Every step can be cancelled and changed later. Rendering costs nothing, so the app does not
  ask first.
- **Point, then say.** Tapping a lyric line or a moment in a take puts a marker into the composer ("Verse 2, line
  3"); then the user says what should happen to it. After each step at most three suggestions to tap.
- **Drop a tune.** An audio file dropped anywhere on Start or on a song, or picked with "Add a tune", becomes the song's
  tune once the app has listened to it, also in the place of another: recordings follow its melody in the song's own
  style, and is as long as the tune. The lyrics are the song's own. A new song's first recording waits for its tune;
  "Go on without it" ends the waiting, "Stop" on a tune's card stops the listening to that one only.
- **Consequences show.** Lyrics or style change → the take reads "no longer matches the lyrics" and offers "Record
  again"; so does a take that does not follow the tune, follows another one or one taken off, or sings it higher or
  lower than it is set. Title changes → the cover offers "Update the title".
- **Variants.** Several takes are recorded; the best is shown with its reason in plain words ("sings all of the
  lyrics"), the rest behind "Listen to 2 more". Rating is one gesture (Keep / Drop). Comparing switches takes at the
  same position in the song.
- **Waiting.** Progress in plain words ("writing the plan", "recording", "polishing"), the place in the queue, "the
  Mac is asleep, it goes on as soon as it wakes". Leaving the page loses nothing.
- **Errors** are Note cards: what happened, one fix ("A line is missing in verse 2. Try again?").

## Words

The interface is English, and so is everything the app writes for the reader on a card; all fixed copy lives in one
module. The conversation answers in the language of the person's message, and lyrics are in the language asked for.
Fixed vocabulary: song, lyrics, style, **cover** (always the image, never a cover version), **tune** (a dropped
recording whose melody the song follows), recording, artist, reference. No jargon outside "Details": not seed, BPM,
LUFS, stems, render, prompt. A card says "rather slow, in a minor key"; "Details" says "84 BPM, A minor".

## Look

- The page takes its hue from the chosen cover; before there is one, from the artist. One accent colour.
- One column on every screen size: composer at the bottom; where the song stands collapses on a phone.
