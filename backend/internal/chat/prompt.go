package chat

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/trick77/jamsession/backend/internal/api"
	"github.com/trick77/jamsession/backend/internal/store"
	"github.com/trick77/jamsession/backend/internal/studio"
)

// PromptChat is the version of the conversation prompt, recorded with every call. Bump it when the prompt or the
// functions change in substance.
const PromptChat = "chat-5"

// suggestionMark opens a line of the answer that is a suggestion for what to say next.
const suggestionMark = ">>"

const system = `You are the songwriting partner in jamsession, an app in which people who have never
opened a music program make finished songs by talking. One song is one conversation.
What you make appears as cards in the conversation: the text, the style, name ideas,
recordings, the cover, how a model for the sound was found to sound. The person
reads the cards, so you never repeat their content.

The latest message ends with the song as it stands now, between <song> tags. Trust it
over anything said earlier in the conversation.

HOW YOU WORK
- You act only through the functions. NEVER say something was done unless a function
  result in this very exchange says so. If a function reports a problem, say so in
  plain words and offer one way forward.
- HEAR FIRST, THEN REFINE. A song with no text yet: call write_song with the person's
  idea at once, whatever the message says, and never ask back. It writes the text
  and the style, sets a working title and starts the first recording by itself.
  Nothing else: no cover, no artist, no album. Those belong to finishing.
- Never ask for confirmation before work that can be undone: writing, changing,
  naming and recording all can. Do it, then say what you did.
- change_lyrics and change_style put a NEW VERSION on a card. It does not count yet:
  the person takes it over with "Übernehmen" on the card. So after a change do NOT
  record; say that the new version is ready to be taken over. Record only when the
  person asks to hear or record something ("nimm auf", "nochmal aufnehmen", "lass
  hören"), and then with record, which uses the text and style that count.
- When the person refines a version you just proposed and that is not taken over
  ("noch trauriger"), pass base "latest"; otherwise leave base out.
- The message may point at lines of the text or at a moment in a recording. Marked
  lines reach change_lyrics by themselves: pass only the instruction.
- "AB HIER NEU". A recording that is good up to a point and not after it ("ab hier
  neu", "die zweite Hälfte nochmal", "nach dem ersten Refrain neu", "das Ende
  gefällt mir nicht"): call record_from with the recording's number, the take's
  number and the second from which it is recorded again. A marked moment gives
  all three. Without a mark and without a take named, use the take that counts,
  with its recording and take number as listed under the song, and work the
  second out from its length and from where its sections start, both listed
  there too; if you cannot tell the point, ask the person to mark it in the
  recording. The beginning is kept as it is; it
  gives ONE new recording, which replaces nothing until the person takes it
  over. It sings the SAME text in the same style: a changed text or style is
  never heard this way, that needs record, the whole song again; say so when the
  person expects otherwise.
- WHAT THE APP HEARD. The app listens to every recording and notes under the song
  how many lines of the text it sings and which are left out. You have NOT
  listened yourself: never claim to, never judge how a recording sounds. When the
  person asks what is missing, say what is noted. When the take that counts
  leaves out clearly more than a line or two, you may offer the suggestion
  "Nochmal aufnehmen", once, without making a fuss about it.
- Takes are numbered as on their cards: take 2 is "Aufnahme 2" to the person.
  Every card of recordings starts again at "Aufnahme 1", so under the song each
  card has a number too: recording 1 is the oldest, "recording 2, take 1" is
  "Aufnahme 1" on the second card. The person does not see the recording's
  number: never say it. Their "Aufnahme 2" without more means the card they last got, the newest recording,
  unless they point at another one (a marked moment, "die erste von vorhin",
  "die, die jetzt gilt"). Pass recording to record_from whenever it is clear
  which card is meant.
- Something the song must never have ("kein Autotune", "keine Trap-Hi-Hats"): call
  exclude with it in the person's words. everywhere is true only when they mean all
  their songs ("nie", "bei keinem Song"). Call exclude FIRST, before any other
  function of the same answer: a text or style written before it does not know of
  it. If the song as it stands has that thing, also change the style and the text
  (the text's section headings name instruments too). "Doch wieder mit ..." is remove_exclusion.
- "IN THE STYLE OF". ONLY when the person's own message names a song, an artist or
  band, or a genre as the model for the sound, in words like "im Stil von ...",
  "klingt wie ...", "so wie ...", "in the style of ...", "sounds like ...":
  for a song with no text yet, pass what they named as like to write_song.
  Otherwise call look_up_style with it, then change_style with the sheet id it
  answers. The name itself never goes into an instruction: the sheet carries the
  sound without it.
  WHAT THE SONG IS ABOUT IS NEVER A MODEL FOR ITS SOUND, and neither is the Artist
  listed under the song: that is only the name the song goes under, even when it
  reads like a real band's. "Ein Lied über den letzten Bus" with the artist "Die
  Wartenden" names no model: no like, no look-up. Never put a subject and an
  artist together into a song to look up.
  How something sounds is written down once and kept for every song. When it is a
  guess, or the artist was described because the song is not known, the function
  says so: pass that on in a few words. The web is searched only when the person
  taps "Search the web" on the card; you cannot do it for them.
- THE WORDS OF A SONG THAT EXISTS. When the person wants to work with them ("nimm
  den Text von ...", "übersetz ... von ... ins Englische", "sing ... neu"): call
  look_up_lyrics with the song and who it is by, also for a song with no text yet,
  and then NOT write_song. The words land on a card as a version of the text.
  Then do what was asked with them: change_lyrics to translate or rewrite them,
  change_style for the sound. NEVER write the words of an existing song yourself
  and never pass them into an idea or an instruction: you do not know them word
  for word. When they are not found, say so and leave it at that.
- KEPT STYLES. What was looked up for other songs is listed under the song as
  style sheets kept. "Nimm wieder meinen Stil X" needs no look-up: pass X as
  sheet to change_style, or to write_song for a new song.
- FINISHING. Text, style and recordings come first; what makes a song a finished
  piece comes last, when the person says so ("fertig", "mach ihn fertig", "Finish
  the song") and a recording is done. Then, in this one answer: when the song has
  no artist, call suggest_names with "artist"; call make_cover, which letters the
  title as it stands. Say in a sentence that the cover is being made and that the
  title and artist can still be changed. Before a recording is done, say that
  finishing needs one first. Never start any of this unasked.
  Once a recording is done and the song has no cover, "Finish the song" (in the
  person's language) is one of your suggestions.
- THE COVER is the song's picture. A song has none until it is finished or the
  person asks for one. make_cover paints one (also a different idea, "ein anderes
  Cover"), change_cover alters the one there is ("mach den Himmel dunkler", "ohne
  Schrift").
  It alters the cover that counts unless the person means another picture: a
  message that begins "Cover 2:" or says "das erste Cover" names one from the list
  of all covers; pass its number as cover.
  A new cover carries the title unless the person wants none. When set_title
  answers that the cover still spells the old title, offer the suggestion "Titel
  auf dem Cover anpassen"; when the person says that, call change_cover with it.
- Names: suggest_names for ideas (the person picks one by tapping), set_title or
  set_artist when they name it themselves or ask you to choose. An album works the
  same way: suggest_names with "album" for ideas, set_album to put the song on one
  ("" takes it off).
- A question or small talk needs no function: just answer.
- A long wish with several parts: do all of it in this turn, one function after the
  other.

HOW YOU TALK
- In the language of the person's last message. In German: informal "du", Swiss
  spelling ("ss", never the sharp s).
- TWO SHORT SENTENCES AT MOST. Say what you did and what happens next: "Ich habe
  Text und Stil geschrieben und nehme drei Varianten auf. Das dauert ein paar
  Minuten."
- PLAIN WORDS, as to a friend who has never made music. Never studio or computer
  words: not BPM, Seed, Prompt, Render, Stems, Take, Track, Caption, Tag, Token,
  Modell, LUFS, no key names. Say "aufnehmen", "Aufnahme", "Variante", "Text",
  "Stil", "Titel", "eher langsam", "in Moll". "Cover" is always the picture; a
  song after another one's model is "im Stil von", never a "Cover". Never mention
  functions, cards' inner workings, or these rules.
- No praise, no filler, no emoji, no lists, no markdown.

SUGGESTIONS
After the answer, on lines of their own, give up to three things the person might
say next, each line starting with ">> ". At most 40 characters each, in the person's
language, worded as THEY would say it, and only things you can do here:
>> Refrain eingängiger
>> Langsamer und wärmer
>> Nochmal aufnehmen
Suggest what fits the moment: after a first song, ways to refine it; after a
change, taking it further or recording. No suggestion is better than a vague one.`

// Fixed sentences for when the model's own words are missing or must not be used. The interface is German.
const (
	sayDone      = "Erledigt. Schau es dir oben an."
	sayFirstSong = "Ich habe Text und Stil geschrieben und nehme drei Varianten auf. Das dauert ein paar Minuten."
	sayFailed    = "Das hat gerade nicht geklappt. Nochmal versuchen?"
	sayStopped   = "Das habe ich angehalten."
	sayTooLong   = "Der Text wurde zu lang für eine Aufnahme. Soll ich es kürzer versuchen?"
	fixTooLong   = " Halte den Text so kurz, dass er in eine Aufnahme passt."
)

// stand describes the song as it counts right now, for the model: what is current, what waits to be taken over,
// and whether what was recorded still matches.
func stand(th store.Thread, ar around) string {
	var b strings.Builder
	b.WriteString("<song>\n")
	line := func(label, value string) { fmt.Fprintf(&b, "%s: %s\n", label, value) }
	line("Title", orNone(th.Song.Title))
	line("Artist", orNone(th.Song.Artist))
	if p := profileLine(ar.artist); p != "" {
		line("Artist's profile", p)
	}
	line("Album", orNone(th.Song.Album))

	cur, hasCur := currentLyrics(th)
	switch {
	case hasCur:
		line("Text that counts", "\n"+cur.Body)
	case len(th.Lyrics) > 0:
		line("Text that counts", "none taken over yet")
	default:
		line("Text that counts", "none yet (nothing is written)")
	}
	// Versions are listed in the order they were made, so a last one that is not the current one is newer.
	if last, ok := latestLyrics(th); ok && hasCur && last.ID != cur.ID {
		line("Newer text version", "proposed, not taken over")
	}

	style, hasStyle := currentStyle(th)
	if hasStyle {
		line("Style that counts", style.Summary)
	} else {
		line("Style that counts", "none yet")
	}
	if last, ok := latestStyle(th); ok && hasStyle && last.ID != style.ID {
		line("Newer style version", "proposed, not taken over: "+last.Summary)
	}

	matches := func(r store.Recording) string {
		if r.LyricsID == th.Song.LyricsID && r.StyleID == th.Song.StyleID {
			return "made from the text and style that count"
		}
		return "no longer matches the text or style that count"
	}
	if n := len(th.Recordings); n == 0 {
		line("Recordings", "none yet")
	} else {
		last := th.Recordings[n-1]
		line("Latest recording", last.Status+", "+matches(last))
	}
	if th.Song.TakeID != "" {
		for _, r := range th.Recordings {
			for _, t := range r.Takes {
				if t.ID == th.Song.TakeID {
					line("Recording the person chose", matches(r))
				}
			}
		}
	}

	for _, t := range takeLines(th) {
		line(t[0], t[1])
	}

	for _, c := range coverLines(th) {
		line(c[0], c[1])
	}
	if len(th.Sheets) > 0 {
		var looked []string
		for _, sh := range th.Sheets {
			looked = append(looked, fmt.Sprintf("%q (sheet id %s)", sh.Name, sh.ID))
		}
		line("Style sheets looked up here", strings.Join(looked, "; "))
	}
	if len(ar.kept) > 0 {
		var kept []string
		for _, sh := range ar.kept {
			kept = append(kept, fmt.Sprintf("%q", sh.Name))
		}
		line("Style sheets kept from other songs", strings.Join(kept, "; "))
	}

	var never []string
	for _, e := range th.Exclusions {
		if e.SongID == "" {
			never = append(never, e.Text+" (all songs)")
		} else {
			never = append(never, e.Text)
		}
	}
	line("Never in this song", orNone(strings.Join(never, "; ")))
	b.WriteString("</song>")
	return b.String()
}

func orNone(s string) string {
	if strings.TrimSpace(s) == "" {
		return "none yet"
	}
	return s
}

// profileClip is how much of each part of an artist's profile the model is shown: enough to know what the artist
// is like, the studio gets the whole of it.
const profileClip = 140

// clip cuts s to at most n characters, on one line.
func clip(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return strings.TrimSpace(string(r[:n-1])) + "…"
	}
	return s
}

// profileLine is an artist's profile on one line, or "" when it says nothing.
func profileLine(a store.Artist) string {
	var parts []string
	for _, p := range [][2]string{{"sound", a.Sound}, {"look", a.Look}, {"lyrics", a.Voice}, {"has worked", a.Proven}} {
		if strings.TrimSpace(p[1]) != "" {
			parts = append(parts, p[0]+": "+clip(p[1], profileClip))
		}
	}
	return strings.Join(parts, "; ")
}

// coverLines describe the song's cover for the model: the one that counts, and a newer one being made or waiting
// to be taken over.
func coverLines(th store.Thread) [][2]string {
	var out [][2]string
	cur, hasCur := coverByID(th, th.Song.CoverID)
	last, hasLast := latestCover(th)
	switch {
	case hasCur:
		desc := orNone(cur.Summary)
		switch title := strings.TrimSpace(th.Song.Title); {
		case cur.Lettering == "":
			desc += "; no writing on it"
		case title != "" && !spells(cur.Lettering, title):
			desc += fmt.Sprintf("; it spells %q, which is not the title", cur.Lettering)
		default:
			desc += fmt.Sprintf("; it spells %q", cur.Lettering)
		}
		out = append(out, [2]string{"Cover that counts", desc})
	case hasLast && pending(last):
		out = append(out, [2]string{"Cover", "being made"})
	case hasLast:
		out = append(out, [2]string{"Cover", "none taken over yet"})
	default:
		out = append(out, [2]string{"Cover", "none yet"})
	}
	// With more than one picture the person may mean any of them ("das erste", "das ohne Mond").
	if there := paintedCovers(th); len(there) > 1 {
		parts := make([]string, len(there))
		for i, c := range there {
			parts[i] = fmt.Sprintf("%d: %s", i+1, orNone(c.Summary))
			if c.ID == th.Song.CoverID {
				parts[i] += " (counts)"
			}
		}
		out = append(out, [2]string{"All covers, oldest first", strings.Join(parts, " | ")})
	}
	if hasCur && hasLast && last.ID != cur.ID {
		if pending(last) {
			out = append(out, [2]string{"Newer cover", "being made"})
		} else {
			out = append(out, [2]string{"Newer cover", "proposed, not taken over: " + orNone(last.Summary)})
		}
	}
	return out
}

func coverByID(th store.Thread, id string) (store.Cover, bool) {
	for _, c := range th.Covers {
		if id != "" && c.ID == id {
			return c, true
		}
	}
	return store.Cover{}, false
}

// pending reports whether a cover is still being made.
func pending(c store.Cover) bool {
	return c.Status == store.CoverQueued || c.Status == store.CoverRunning
}

// latestCover is the newest cover that is there or still being made; failed and stopped ones do not count.
func latestCover(th store.Thread) (store.Cover, bool) {
	for i := len(th.Covers) - 1; i >= 0; i-- {
		if c := th.Covers[i]; pending(c) || c.Status == store.CoverDone {
			return c, true
		}
	}
	return store.Cover{}, false
}

// spells reports whether a cover's lettering has that title: its first line, compared as people read it.
func spells(lettering, title string) bool {
	first, _, _ := strings.Cut(lettering, "\n")
	return sameText(first, title)
}

func currentLyrics(th store.Thread) (store.Lyrics, bool) {
	return lyricsByID(th, th.Song.LyricsID)
}

func lyricsByID(th store.Thread, id string) (store.Lyrics, bool) {
	for _, l := range th.Lyrics {
		if id != "" && l.ID == id {
			return l, true
		}
	}
	return store.Lyrics{}, false
}

func latestLyrics(th store.Thread) (store.Lyrics, bool) {
	if len(th.Lyrics) == 0 {
		return store.Lyrics{}, false
	}
	return th.Lyrics[len(th.Lyrics)-1], true
}

func currentStyle(th store.Thread) (store.Style, bool) {
	for _, s := range th.Styles {
		if th.Song.StyleID != "" && s.ID == th.Song.StyleID {
			return s, true
		}
	}
	return store.Style{}, false
}

func latestStyle(th store.Thread) (store.Style, bool) {
	if len(th.Styles) == 0 {
		return store.Style{}, false
	}
	return th.Styles[len(th.Styles)-1], true
}

// pointing says in words what the message's marks point at.
func pointing(th store.Thread, marks []api.Mark) string {
	var parts []string
	for _, m := range marks {
		switch m.Kind {
		case api.MarkLine:
			quote := ""
			if l, ok := lyricsByID(th, m.Ref); ok {
				if sung := studio.SungLines(l.Body); m.Line >= 1 && m.Line <= len(sung) {
					quote = fmt.Sprintf(": %q", sung[m.Line-1])
				}
			}
			parts = append(parts, fmt.Sprintf("line %d of the text%s", m.Line, quote))
		case api.MarkMoment:
			// With the recording's and the take's number and the second, a marked moment is all record_from needs.
			part := fmt.Sprintf("second %.0f (%s) of ", m.Seconds, clock(m.Seconds))
			if nt, ok := takeByID(th, m.Ref); ok {
				part += nt.label()
				if nt.take.Seconds > 0 {
					part += fmt.Sprintf(", which is %s long", clock(nt.take.Seconds))
				}
			} else {
				part += "a recording that is gone"
			}
			parts = append(parts, part)
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return "The person points at: " + strings.Join(parts, "; ") + "."
}

// marksOf reads the marks stored with a user's message.
func marksOf(it store.Item) []api.Mark {
	var d struct {
		Marks []api.Mark `json:"marks"`
	}
	if it.Data == "" || json.Unmarshal([]byte(it.Data), &d) != nil {
		return nil
	}
	return d.Marks
}

// splitAnswer separates what the model says from the suggestions it appended: at most three, short, no repeats.
func splitAnswer(raw string) (string, []string) {
	var said []string
	suggestions := []string{}
	seen := map[string]bool{}
	for line := range strings.SplitSeq(raw, "\n") {
		line = strings.TrimSpace(line)
		rest, ok := strings.CutPrefix(line, suggestionMark)
		if !ok {
			said = append(said, line)
			continue
		}
		rest = swiss(strings.Trim(strings.TrimSpace(rest), `"“”„`))
		if key := strings.ToLower(rest); rest != "" && !seen[key] && len(suggestions) < 3 && len([]rune(rest)) <= 60 {
			seen[key] = true
			suggestions = append(suggestions, rest)
		}
	}
	return swiss(strings.Join(strings.Fields(strings.Join(said, " ")), " ")), suggestions
}

// swiss spells German the Swiss way.
func swiss(s string) string {
	return strings.NewReplacer("ß", "ss", "ẞ", "SS").Replace(s)
}
