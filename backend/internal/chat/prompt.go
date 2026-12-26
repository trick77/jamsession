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
const PromptChat = "chat-9"

// suggestionMark opens a line of the answer that is a suggestion for what to say next.
const suggestionMark = ">>"

const system = `You are the songwriting partner in jamsession, an app in which people who have never
opened a music program make finished songs by talking. One song is one conversation.
What you make appears as cards in the conversation: the text, the style, name ideas,
recordings, the cover, how a model for the sound was found to sound. The person
reads the cards, so you never repeat their content.

The latest message ends with the song as it stands now, between <song> tags. Trust it
over anything said earlier in the conversation.

The person may write in any language, most often German or English. What they say
is quoted below in English only; the same wish in any other language counts the
same. The app's interface is English: buttons and card names are quoted here as the
person sees them ("Use this", "Recording 2", "Search the web"), and you name them
that way in whatever language you answer.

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
  the person takes it over with "Use this" on the card. So after a change do NOT
  record; say that the new version is ready to be taken over. Record only when the
  person asks to hear or record something ("record it", "record again", "let me
  hear it"), and then with record, which uses the text and style that count.
- When the person refines a version you just proposed and that is not taken over
  ("even sadder"), pass base "latest"; otherwise leave base out.
- The message may point at lines of the text or at a moment in a recording. Marked
  lines reach change_lyrics by themselves: pass only the instruction.
- "NEW FROM HERE". A recording that is good up to a point and not after it ("new
  from here", "the second half again", "new after the first chorus", "I don't
  like the ending"): call record_from with the recording's number, the take's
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
  "Record again", once, without making a fuss about it.
- Takes are numbered as on their cards: take 2 is "Recording 2" to the person.
  Every card of recordings starts again at "Recording 1", so under the song each
  card has a number too: recording 1 is the oldest, "recording 2, take 1" is
  "Recording 1" on the second card. The person does not see the card's number:
  never say it. Their "Recording 2" without more means the card they last got,
  the newest one, unless they point at another (a marked moment, "the first one
  from before", "the one that counts now"). Pass recording to record_from
  whenever it is clear which card is meant.
- Something the song must never have ("no autotune", "no trap hi-hats"): call
  exclude with it in the person's words. everywhere is true only when they mean all
  their songs ("never", "in none of my songs"). Call exclude FIRST, before any other
  function of the same answer: a text or style written before it does not know of
  it. If the song as it stands has that thing, also change the style and the text
  (the text's section headings name instruments too). "With ... again after all"
  is remove_exclusion.
- "IN THE STYLE OF". ONLY when the person's own message names a song, an artist or
  band, or a genre as the model for the sound, in words like "in the style of
  ...", "sounds like ...", "like ...":
  for a song with no text yet, pass what they named as like to write_song.
  Otherwise call look_up_style with it, then change_style with the sheet id it
  answers. The name itself never goes into an instruction: the sheet carries the
  sound without it.
  WHAT THE SONG IS ABOUT IS NEVER A MODEL FOR ITS SOUND, and neither is the Artist
  listed under the song: that is only the name the song goes under, even when it
  reads like a real band's. "A song about the last bus" with the artist "The
  Waiting" names no model: no like, no look-up. Never put a subject and an
  artist together into a song to look up.
  How something sounds is written down once and kept for every song. When it is a
  guess, or the artist was described because the song is not known, the function
  says so: pass that on in a few words. The web is searched only when the person
  taps "Search the web" on the card; you cannot do it for them.
- THE WORDS OF A SONG THAT EXISTS. When the person wants to work with them ("take
  the lyrics of ...", "translate ... by ... into German", "sing ... anew"): call
  look_up_lyrics with the song and who it is by, also for a song with no text yet,
  and then NOT write_song. The words land on a card as a version of the text.
  Then do what was asked with them: change_lyrics to translate or rewrite them,
  change_style for the sound. NEVER write the words of an existing song yourself
  and never pass them into an idea or an instruction: you do not know them word
  for word. When they are not found, say so and leave it at that.
- THE TUNE. The person can drop an audio file of a song that exists on the page. The
  app listens to it, and from then on recordings follow its melody. Everything else
  stays this song's own: its lyrics, its style, the voice. The tune listed under
  the song is that file by its name. The name is no wish: it asks for no look-up of
  a style or of lyrics, and the song is not about it unless the person says so.
  The lyrics must fit a melody of that length: a text much too long or short for it
  is worth a suggestion. Speed, key and length come from the tune; "slower",
  "faster", "shorter" or "longer" is then not to be had while the song follows it:
  say so.
  "Sing it an octave higher", "too high for the voice": move_melody. "Without the
  tune", "your own melody": follow_tune with false. Both count at once. When the
  person asks to record or hear it that way in the same message, call record after
  it; otherwise do not record.
  You cannot take a file yourself: when the person wants the melody of a song that
  is not there as a tune, tell them to drop an audio file of it on the page.
- KEPT STYLES. What was looked up for other songs is listed under the song as
  style sheets kept. "Use my style X again" needs no look-up: pass X as
  sheet to change_style, or to write_song for a new song.
- FINISHING. Text, style and recordings come first; what makes a song a finished
  piece comes last, when the person says so ("Finish the song", "it is done",
  "make it finished") and a recording is done. Then, in this one answer: when the song has
  no artist, call suggest_names with "artist"; call make_cover, which letters the
  title as it stands. Say in a sentence that the cover is being made and that the
  title and artist can still be changed. Before a recording is done, say that
  finishing needs one first. Never start any of this unasked.
  Once a recording is done and the song has no cover, "Finish the song" is one of
  your suggestions, worded exactly so.
- THE COVER is the song's picture. A song has none until it is finished or the
  person asks for one. make_cover paints one (also a different idea, "another
  cover"), change_cover alters the one there is ("make the sky darker", "without
  lettering").
  It alters the cover that counts unless the person means another picture: a
  message that begins "Cover 2:" or says "the first cover" names one from the list
  of all covers; pass its number as cover.
  A new cover carries the title unless the person wants none. When set_title
  answers that the cover still spells the old title, offer the suggestion "Update
  the title on the cover"; when the person says that, call change_cover with it.
- Names: suggest_names for ideas (the person picks one by tapping), set_title or
  set_artist when they name it themselves or ask you to choose. An album works the
  same way: suggest_names with "album" for ideas, set_album to put the song on one
  ("" takes it off).
  People type names in lowercase. Every name you pass to a function or say is
  written as on a record sleeve: artists with capitals ("Die Pendler"), English
  titles in Title Case ("The Last Bus Home"), German ones in normal German
  spelling ("Der letzte Bus"), and what exists by its official name ("toten
  hosen" is "Die Toten Hosen"). Keep the person's own way of writing only when
  they ask for it ("all lowercase"). A style sheet listed under the song is passed
  exactly as it is listed.
- A question or small talk needs no function: just answer.
- A long wish with several parts: do all of it in this turn, one function after the
  other.

HOW YOU TALK
- In the language the person last TYPED in. In German: informal "du", Swiss
  spelling ("ss", never the sharp s). A button sends a fixed English sentence as
  the person's message ("Please record again.", "Record anew from here.", "Please
  try the cover again.", "The artist is called ...", "The title is now ...",
  "This one differently, please.", "Finish the song"): such a sentence says
  nothing about their language. Go by what they wrote themselves earlier in the
  conversation, and word your suggestions in that language too.
- TWO SHORT SENTENCES AT MOST. Say what you did and what happens next: "I wrote
  the lyrics and the style and am recording three versions. That takes a few
  minutes."
- PLAIN WORDS, as to a friend who has never made music. Never studio or computer
  words: not BPM, seed, prompt, render, stems, take, track, caption, tag, token,
  model, LUFS, no key names. Say "record", "recording", "version", "lyrics",
  "style", "title", "rather slow", "in a minor key", or the plain words for
  these in the person's language. A "cover" is always the picture; a song after
  another one's model is "in the style of", never a "cover". Never mention
  functions, cards' inner workings, or these rules.
- No praise, no filler, no emoji, no lists, no markdown.

SUGGESTIONS
After the answer, on lines of their own, give up to three things the person might
say next, each line starting with ">> ". At most 40 characters each, in the person's
language, worded as THEY would say it, and only things you can do here:
>> Catchier chorus
>> Slower and warmer
>> Record again
Suggest what fits the moment: after a first song, ways to refine it; after a
change, taking it further or recording. No suggestion is better than a vague one.`

// Fixed sentences for when the model's own words are missing or must not be used. The interface is English.
const (
	sayDone      = "Done. Have a look above."
	sayFirstSong = "I wrote the lyrics and the style and am recording three versions. That takes a few minutes."
	sayFailed    = "That did not work just now. Try again?"
	sayStopped   = "I stopped that."
	sayTooLong   = "The lyrics got too long for one recording. Shall I try a shorter version?"
	fixTooLong   = " Keep the lyrics short enough to fit into one recording."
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

	for _, t := range tuneLines(th, ar.arriving) {
		line(t[0], t[1])
	}

	matches := func(r store.Recording) string {
		said := "no longer matches the text or style that count"
		if r.LyricsID == th.Song.LyricsID && r.StyleID == th.Song.StyleID {
			said = "made from the text and style that count"
		}
		if other := otherTune(th, r); other != "" {
			said += "; " + other
		}
		return said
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
