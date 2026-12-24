# UX

The rules every screen follows. Visual direction: `mockups/chat-e.html`; the whole flow: `mockups/flow.html`.

Audience: people who want good, finished songs from AI and have never opened a music program. The test for any
feature: does someone manage who cannot name a tempo or a key? If not, it is automated or sits behind "Details".

## One idea

**Every thing has a conversation.** A song, an album and an artist are used the same way: say what you want; what the
app makes appears as a card in the thread. No forms, no tabs, no dialogs, no sidebar.

## Places

- **Start**: one field ("Worum soll es gehen?") with "von wem?", below it the library as covers, artist → album →
  song.
- **Song**: the thread.
- **Künstler**: a readable profile and the artist's albums.
- The player bar sits at the bottom of all three.

## The state of a song ("Stand")

A thread produces many versions. What counts stands at the top of the song: title, lyrics, style, cover, take.
A card either carries "Aktuell" or offers one main action, "Übernehmen". Tapping a part of the Stand jumps to its
card. Older versions stay where they were made.

## Cards

One family, one anatomy: what it is, the content, one main action, at most two secondary ones, "Details".

| Card | Holds |
|---|---|
| Text | lyrics, by section; a line can be tapped |
| Stil | how the song sounds, as sentences |
| Namen | suggestions for title, album or artist as chips |
| Cover | image variants in a strip |
| Aufnahme | a take: play, running lyrics, why it was picked, rating |
| Vorlage | an uploaded piece to reinterpret |
| Fortschritt | work in progress, in plain words |
| Hinweis | a problem and one proposed fix |

## Behaviour

- **Hear first, then refine.** One sentence is enough: the app writes title, lyrics and style, shows them and records
  at once; the cover is made alongside. Every step can be cancelled and changed later. Rendering costs nothing, so
  the app does not ask first.
- **Point, then say.** Tapping a lyric line or a moment in a take puts a marker into the composer ("Strophe 2,
  Zeile 3"); then the user says what should happen to it. After each step at most three suggestions to tap.
- **Consequences show.** Lyrics or style change → the take reads "passt nicht mehr zum Text" and offers "Neu
  aufnehmen". Title changes → the cover offers "Titel anpassen".
- **Variants.** Several takes are recorded; the best is shown with its reason in plain words ("singt den ganzen
  Text"), the rest behind "2 weitere anhören". Rating is one gesture (Behalten / Weg). Comparing switches takes at
  the same position in the song.
- **Waiting.** Progress in plain words ("schreibt den Plan", "nimmt auf", "poliert"), the place in the queue, "der
  Mac schläft, es geht weiter, sobald er wach ist". Leaving the page loses nothing.
- **Errors** are Hinweis cards: what happened, one fix ("In Strophe 2 fehlt eine Zeile. Nochmal versuchen?").

## Words

The interface is German; all copy lives in one module. Fixed vocabulary: Song, Text, Stil, **Cover** (the image),
**Neuinterpretation** (a cover version), Aufnahme, Künstler. No jargon outside "Details": not Seed, BPM, LUFS,
Stems, Render, Prompt. A card says "eher langsam, in Moll"; "Details" says "84 BPM, a-Moll" and offers "genau so
nochmal".

## Look

- The page takes its hue from the chosen cover; before there is one, from the artist. One accent colour.
- One column on every screen size: composer at the bottom, the Stand collapses on a phone.
