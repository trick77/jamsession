package chat

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/trick77/jamsession/backend/internal/store"
	"github.com/trick77/jamsession/backend/internal/studio"
)

// cover puts a cover of that status into the store, as the painter would have.
func (e *env) cover(songID, lettering, status string, use bool) store.Cover {
	e.t.Helper()
	ctx := e.t.Context()
	c, err := e.st.AddCover(ctx, store.Cover{SongID: songID, Summary: "Ein Bus im Regen.", Prompt: "a bus", Lettering: lettering})
	if err != nil {
		e.t.Fatal(err)
	}
	if status != store.CoverQueued {
		c.Status = status
		if status == store.CoverDone {
			c.File, c.Hue = "covers/"+c.ID+".jpg", 210
		}
		if err := e.st.UpdateCover(ctx, c); err != nil {
			e.t.Fatal(err)
		}
	}
	if use {
		if err := e.st.UseCover(ctx, songID, c.ID); err != nil {
			e.t.Fatal(err)
		}
	}
	if c, err = e.st.Cover(ctx, c.ID); err != nil {
		e.t.Fatal(err)
	}
	return c
}

// artist puts the song under an artist with a profile.
func (e *env) artist(songID string) store.Artist {
	e.t.Helper()
	ctx := e.t.Context()
	if err := e.st.SetArtist(ctx, songID, "Die Pendler"); err != nil {
		e.t.Fatal(err)
	}
	a, err := e.st.Artist(ctx, e.thread(songID).Song.ArtistID)
	if err != nil {
		e.t.Fatal(err)
	}
	a.Sound, a.Look, a.Voice, a.Proven = "Rauer Gesang, viel Gitarre.", "Gemalt, viel Blau.", "Erzählt in der Ich-Form.", "Refrain mit Chor"
	if err := e.st.UpdateArtist(ctx, a); err != nil {
		e.t.Fatal(err)
	}
	return a
}

func TestFirstDraftStartsACover(t *testing.T) {
	t.Run("alongside the recording", func(t *testing.T) {
		e := newFullEnv(t, script(
			does(call(toolWriteSong, `{"idea":"Heimkommen"}`), call(toolMakeCover, `{}`)),
			says("Ich habe Text und Stil geschrieben und nehme drei Varianten auf."),
		))
		s := e.song()
		a := e.artist(s.ID)
		e.say(s.ID, "Ein Lied übers Heimkommen")

		th := e.answered(s.ID, store.ItemAssistant, 1)
		if got, want := kinds(th), "user names lyrics style assistant"; got != want {
			t.Fatalf("thread %q, want %q", got, want)
		}
		got := e.paint.paintings()
		if len(got) != 1 || got[0].songID != s.ID || got[0].req.Lettering != "Komm heim" || got[0].req.BaseID != "" ||
			got[0].req.Summary != "Ein Bus im Regen." || got[0].req.Prompt == "" {
			t.Fatalf("paintings %+v, want exactly one new picture that spells the title", got)
		}
		briefs := e.studio.coverBriefs()
		if len(briefs) != 1 {
			t.Fatalf("cover briefs %d, want 1", len(briefs))
		}
		if b := briefs[0]; b.SongID != s.ID || b.Title != "Komm heim" || b.Artist != "Die Pendler" || b.Lyrics != theDraft.Lyrics ||
			b.StyleSummary != theDraft.Style.Summary || b.ArtistLook != a.Look || !b.Lettering || b.Base != nil || b.Instruction != "" {
			t.Errorf("cover brief %+v", b)
		}
		if len(e.rec.recordings()) != 1 {
			t.Errorf("recordings %d, want the first one", len(e.rec.recordings()))
		}
		// The song is written for its artist.
		if d := e.studio.drafts[0]; d.ArtistSound != a.Sound || d.ArtistVoice != a.Voice || d.ArtistProven != a.Proven {
			t.Errorf("draft request %+v", d)
		}
		reqs := e.llm.requests()
		if msg := reqs[0].Messages[len(reqs[0].Messages)-1].Text; !strings.Contains(msg, "Artist's profile: sound: Rauer Gesang, viel Gitarre.; look: Gemalt, viel Blau.") {
			t.Errorf("the model is not shown the artist's profile:\n%s", msg)
		}
		res := toolResults(reqs[1])
		if len(res) != 2 || !strings.Contains(res[0], "A cover is being made alongside.") || !strings.Contains(res[1], "already started in this turn") {
			t.Errorf("results %q", res)
		}
	})

	t.Run("also when the model did not act", func(t *testing.T) {
		e := newFullEnv(t, script(says("Worum soll es gehen?")))
		s := e.song()
		e.say(s.ID, "Etwas mit Regen")
		e.answered(s.ID, store.ItemAssistant, 1)
		if got := e.paint.paintings(); len(got) != 1 || got[0].req.Lettering != "Komm heim" {
			t.Errorf("paintings %+v", got)
		}
	})

	for name, breakIt := range map[string]func(e *env){
		"the painter fails": func(e *env) { e.paint.err = errors.New("no credit") },
		"the brief fails":   func(e *env) { e.studio.coverErr = errors.New("upstream down") },
	} {
		t.Run(name, func(t *testing.T) {
			e := newFullEnv(t, script(does(call(toolWriteSong, `{"idea":"Heimkommen"}`)), says("Der Song ist geschrieben.")))
			breakIt(e)
			s := e.song()
			e.say(s.ID, "Ein Lied übers Heimkommen")
			// A cover that cannot be started is no failed turn: the song is written and being recorded.
			th := e.answered(s.ID, store.ItemAssistant, 1)
			if got, want := kinds(th), "user names lyrics style assistant"; got != want {
				t.Fatalf("thread %q, want %q", got, want)
			}
			if res := toolResults(e.llm.requests()[1]); strings.Contains(res[0], "cover") || !strings.Contains(res[0], "first recording has started") {
				t.Errorf("result %q", res)
			}
			if len(e.rec.recordings()) != 1 {
				t.Errorf("recordings %d", len(e.rec.recordings()))
			}
		})
	}

	t.Run("not for a second song in a written one", func(t *testing.T) {
		e := newFullEnv(t, script(does(call(toolWriteSong, `{"idea":"etwas anderes"}`)), says("Die neue Fassung liegt bereit.")))
		s, _, _ := e.written()
		e.say(s.ID, "schreib es ganz neu")
		e.answered(s.ID, store.ItemAssistant, 1)
		if got := e.paint.paintings(); len(got) != 0 {
			t.Errorf("paintings %+v", got)
		}
	})

	t.Run("not without an image service", func(t *testing.T) {
		e := newEnv(t, script(does(call(toolWriteSong, `{"idea":"Heimkommen"}`)), says("Der Song ist geschrieben.")))
		s := e.song()
		e.say(s.ID, "Ein Lied übers Heimkommen")
		e.answered(s.ID, store.ItemAssistant, 1)
		if got := e.studio.coverBriefs(); len(got) != 0 {
			t.Errorf("a cover was briefed with nobody to paint it: %+v", got)
		}
		if res := toolResults(e.llm.requests()[1]); strings.Contains(res[0], "cover") {
			t.Errorf("result %q", res)
		}
	})
}

func TestMakeCover(t *testing.T) {
	e := newFullEnv(t, script(
		does(call(toolMakeCover, `{"instruction":"gemalt, viel Blau"}`), call(toolMakeCover, `{}`), call(toolChangeCover, `{"instruction":"dunkler"}`)),
		says("Das Cover entsteht."),
		does(call(toolMakeCover, `{"with_title":false}`)),
		says("Ein zweites Cover entsteht."),
	))
	s, lyrics, style := e.written()
	a := e.artist(s.ID)
	e.say(s.ID, "mach ein Cover, gemalt, viel Blau")

	th := e.answered(s.ID, store.ItemAssistant, 1)
	if got, want := kinds(th), "user assistant"; got != want {
		t.Fatalf("thread %q, want %q", got, want)
	}
	got := e.paint.paintings()
	if len(got) != 1 || got[0].songID != s.ID || got[0].req.Lettering != "Komm heim" || got[0].req.BaseID != "" {
		t.Fatalf("paintings %+v, want one new picture with the title", got)
	}
	if b := e.studio.coverBriefs()[0]; b.SongID != s.ID || b.Title != "Komm heim" || b.Artist != "Die Pendler" || b.Lyrics != lyrics.Body ||
		b.StyleSummary != style.Summary || b.ArtistLook != a.Look || b.Instruction != "gemalt, viel Blau" || !b.Lettering || b.Base != nil {
		t.Errorf("cover brief %+v", b)
	}
	res := toolResults(e.llm.requests()[1])
	if len(res) != 3 || !strings.Contains(res[0], "A new cover is being made (Ein Bus im Regen. It spells \"Komm heim\".)") ||
		!strings.Contains(res[0], "It becomes the song's cover when it is done.") {
		t.Fatalf("results %q", res)
	}
	// One cover per turn, whichever function asks for the second.
	for _, r := range res[1:] {
		if !strings.Contains(r, "already started in this turn") {
			t.Errorf("result %q", r)
		}
	}

	// A further cover of a song that has one, this time without writing.
	e.cover(s.ID, "Komm heim", store.CoverDone, true)
	e.say(s.ID, "noch eins, ohne Schrift")
	e.answered(s.ID, store.ItemAssistant, 2)
	got = e.paint.paintings()
	if len(got) != 2 || got[1].req.Lettering != "" || got[1].req.BaseID != "" {
		t.Fatalf("paintings %+v", got)
	}
	if b := e.studio.coverBriefs()[1]; b.Lettering || b.Base != nil {
		t.Errorf("cover brief %+v", b)
	}
	if res := toolResults(e.llm.requests()[3]); !strings.Contains(res[0], "No writing on it.") || !strings.Contains(res[0], "does NOT count yet") {
		t.Errorf("result %q", res)
	}
}

// "Das erste Cover, aber mit Mond": the model is shown the pictures numbered and can name the one to change.
func TestChangeCover_anOlderPicture(t *testing.T) {
	e := newFullEnv(t, script(
		does(call(toolChangeCover, `{"instruction":"mit Mond","cover":4}`), call(toolChangeCover, `{"instruction":"mit Mond","cover":1}`)),
		says("Mache ich."),
	))
	s, _, _ := e.written()
	first := e.cover(s.ID, "Komm heim", store.CoverDone, false)
	e.cover(s.ID, "Komm heim", store.CoverFailed, false) // no picture: not counted
	e.cover(s.ID, "Komm heim", store.CoverDone, true)
	e.say(s.ID, "Das erste Cover, aber mit Mond")
	e.answered(s.ID, store.ItemAssistant, 1)

	got := e.paint.paintings()
	if len(got) != 1 || got[0].req.BaseID != first.ID {
		t.Fatalf("painted %+v, want one change of the first cover %s", got, first.ID)
	}
	reqs := e.llm.requests()
	if msg := reqs[0].Messages[len(reqs[0].Messages)-1].Text; !strings.Contains(msg,
		"All covers, oldest first: 1: Ein Bus im Regen. | 2: Ein Bus im Regen. (counts)") {
		t.Errorf("the model is not shown the covers by number: %s", msg)
	}
	res := toolResults(reqs[1])
	if len(res) != 2 || !strings.Contains(res[0], "there is no cover 4; the song has 2") || !strings.Contains(res[1], "does NOT count yet") {
		t.Errorf("function results %q", res)
	}
}

func TestChangeCover(t *testing.T) {
	for name, tc := range map[string]struct {
		// covers puts the song's covers into the store and returns the one to be changed, if any.
		covers  func(e *env, songID string) *store.Cover
		want    string
		letters bool
	}{
		"no cover": {
			covers: func(*env, string) *store.Cover { return nil },
			want:   "NOT DONE: the song has no cover yet to change",
		},
		"only failed ones": {
			covers: func(e *env, id string) *store.Cover {
				e.cover(id, "Komm heim", store.CoverFailed, false)
				return nil
			},
			want: "NOT DONE: the song has no cover yet to change",
		},
		"still being made": {
			covers: func(e *env, id string) *store.Cover {
				e.cover(id, "Komm heim", store.CoverRunning, false)
				return nil
			},
			want: "NOT DONE: the cover is still being made",
		},
		"the one that counts": {
			covers: func(e *env, id string) *store.Cover {
				c := e.cover(id, "Komm heim", store.CoverDone, true)
				e.cover(id, "", store.CoverDone, false) // a newer proposal is not what "the cover" means
				return &c
			},
			want:    "It replaces the song's cover when it is done.",
			letters: true,
		},
		"none counts: the newest finished one": {
			covers: func(e *env, id string) *store.Cover {
				e.cover(id, "Komm heim", store.CoverDone, false)
				c := e.cover(id, "", store.CoverDone, false)
				e.cover(id, "Komm heim", store.CoverRunning, false)
				return &c
			},
			want: "It does NOT count yet",
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := newFullEnv(t, script(does(call(toolChangeCover, `{"instruction":"mach den Himmel dunkler"}`)), says("Mache ich.")))
			s, lyrics, _ := e.written()
			base := tc.covers(e, s.ID)
			e.say(s.ID, "mach den Himmel dunkler")
			th := e.answered(s.ID, store.ItemAssistant, 1)
			if got, want := kinds(th), "user assistant"; got != want {
				t.Fatalf("thread %q, want %q", got, want)
			}
			res := toolResults(e.llm.requests()[1])
			if len(res) != 1 || !strings.Contains(res[0], tc.want) {
				t.Fatalf("result %q, want it to contain %q", res, tc.want)
			}
			got := e.paint.paintings()
			if base == nil {
				if len(got) != 0 || len(e.studio.coverBriefs()) != 0 {
					t.Errorf("painted without a cover to change: %+v", got)
				}
				return
			}
			// The fake brief names no base: which picture is changed is said here.
			if len(got) != 1 || got[0].req.BaseID != base.ID {
				t.Fatalf("paintings %+v, want one edit of %s", got, base.ID)
			}
			b := e.studio.coverBriefs()[0]
			if b.Base == nil || b.Base.ID != base.ID || b.Instruction != "mach den Himmel dunkler" || b.Lettering != tc.letters ||
				b.Title != "Komm heim" || b.Lyrics != lyrics.Body {
				t.Errorf("cover brief %+v", b)
			}
			if !strings.Contains(res[0], "The changed cover is being made") {
				t.Errorf("result %q", res[0])
			}
		})
	}

	t.Run("nothing said", func(t *testing.T) {
		e := newFullEnv(t, script(does(call(toolChangeCover, `{"instruction":" "}`), call(toolMakeCover, `nope`)), says("Was soll ich ändern?")))
		s, _, _ := e.written()
		e.cover(s.ID, "Komm heim", store.CoverDone, true)
		e.say(s.ID, "ändere das Cover")
		e.answered(s.ID, store.ItemAssistant, 1)
		res := toolResults(e.llm.requests()[1])
		if len(res) != 2 || !strings.Contains(res[0], "NOT DONE: no change to the cover given") || !strings.Contains(res[1], "NOT DONE: the arguments of make_cover") {
			t.Errorf("results %q", res)
		}
		if len(e.paint.paintings()) != 0 {
			t.Error("painted")
		}
	})

	t.Run("a song with nothing to picture", func(t *testing.T) {
		// The model is held to write_song first; make_cover before it finds no text.
		e := newFullEnv(t, script(does(call(toolMakeCover, `{}`), call(toolWriteSong, `{"idea":"Regen"}`)), says("Geschrieben.")))
		s := e.song()
		e.say(s.ID, "ein Lied über Regen")
		e.answered(s.ID, store.ItemAssistant, 1)
		if res := toolResults(e.llm.requests()[1]); !strings.HasPrefix(res[0], "NOT DONE: the song has no text yet to picture") {
			t.Errorf("results %q", res)
		}
	})
}

func TestCovers_noImageService(t *testing.T) {
	e := newEnv(t, script(
		does(call(toolMakeCover, `{}`), call(toolChangeCover, `{"instruction":"dunkler"}`), call(toolSetTitle, `{"title":"Linie 31"}`)),
		says("Covers kann ich hier leider nicht machen."),
	))
	s, _, _ := e.written()
	e.cover(s.ID, "Komm heim", store.CoverDone, true)
	e.say(s.ID, "mach ein Cover")

	// Not being able to paint is an answer, not a failure: the conversation goes on.
	th := e.answered(s.ID, store.ItemAssistant, 1)
	if got, want := kinds(th), "user assistant"; got != want {
		t.Fatalf("thread %q, want %q", got, want)
	}
	res := toolResults(e.llm.requests()[1])
	if len(res) != 3 {
		t.Fatalf("results %q", res)
	}
	for _, r := range res[:2] {
		if !strings.HasPrefix(r, "NOT DONE: covers cannot be made here") {
			t.Errorf("result %q", r)
		}
	}
	// Nobody could adapt the cover, so nobody is told to offer it.
	if res[2] != `The title is now "Linie 31".` {
		t.Errorf("result %q", res[2])
	}
	if len(e.studio.coverBriefs()) != 0 {
		t.Error("a cover was briefed with nobody to paint it")
	}
}

func TestSetTitle_coverThatSpellsTheOldOne(t *testing.T) {
	const reminder = "Titel auf dem Cover anpassen"
	for name, tc := range map[string]struct {
		covers func(e *env, songID string)
		title  string
		remind bool
	}{
		"the cover spells the old title": {func(e *env, id string) { e.cover(id, "Komm heim", store.CoverDone, true) }, "Linie 31", true},
		"with the artist below it":       {func(e *env, id string) { e.cover(id, "Komm heim\nDie Pendler", store.CoverDone, true) }, "Linie 31", true},
		"only the case differs":          {func(e *env, id string) { e.cover(id, "Komm heim", store.CoverDone, true) }, "KOMM HEIM", false},
		"no writing on the cover":        {func(e *env, id string) { e.cover(id, "", store.CoverDone, true) }, "Linie 31", false},
		"no cover":                       {func(*env, string) {}, "Linie 31", false},
		"a cover still being made":       {func(e *env, id string) { e.cover(id, "Komm heim", store.CoverQueued, false) }, "Linie 31", true},
		"a failed cover":                 {func(e *env, id string) { e.cover(id, "Komm heim", store.CoverFailed, false) }, "Linie 31", false},
	} {
		t.Run(name, func(t *testing.T) {
			e := newFullEnv(t, script(does(call(toolSetTitle, fmt.Sprintf(`{"title":%q}`, tc.title))), says("Der Titel ist geändert.")))
			s, _, _ := e.written()
			tc.covers(e, s.ID)
			e.say(s.ID, "nenn es "+tc.title)
			th := e.answered(s.ID, store.ItemAssistant, 1)
			if th.Song.Title != tc.title {
				t.Errorf("title %q", th.Song.Title)
			}
			res := toolResults(e.llm.requests()[1])
			if len(res) != 1 || !strings.HasPrefix(res[0], fmt.Sprintf("The title is now %q.", tc.title)) {
				t.Fatalf("result %q", res)
			}
			if got := strings.Contains(res[0], reminder) && strings.Contains(res[0], toolChangeCover); got != tc.remind {
				t.Errorf("reminded %v, want %v: %q", got, tc.remind, res[0])
			}
			// The title changed, the cover was not touched.
			if len(e.paint.paintings()) != 0 {
				t.Error("the cover was changed unasked")
			}
		})
	}
}

func TestAlbum(t *testing.T) {
	e := newEnv(t, script(
		does(call(toolSuggestNames, `{"what":"album","instruction":"kurz"}`), call(toolSetAlbum, `{"title":" Zweite Platte "}`), call(toolSetAlbum, `{}`)),
		says("Der Song ist jetzt auf dem Album."),
		does(call(toolSetAlbum, `{"title":""}`)),
		says("Der Song ist auf keinem Album mehr."),
	))
	ctx := t.Context()
	s, lyrics, _ := e.written()
	e.artist(s.ID)
	other, err := e.st.CreateSong(ctx, "Die Pendler")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.st.SetAlbum(ctx, other.ID, "Erste Platte"); err != nil {
		t.Fatal(err)
	}
	e.say(s.ID, "auf welches Album?")

	th := e.answered(s.ID, store.ItemAssistant, 1)
	if got, want := kinds(th), "user names assistant"; got != want {
		t.Fatalf("thread %q, want %q", got, want)
	}
	if d := data(t, th.Items[1]); d["what"] != "album" || fmt.Sprint(d["names"]) != "[Erster Zweiter Dritter]" {
		t.Errorf("names card %v", d)
	}
	// No album the artist has is suggested as new, and none named after the one song.
	n := e.studio.names[0]
	if n.What != studio.NameAlbum || n.Instruction != "kurz" || n.Lyrics != lyrics.Body || !slices.Equal(n.Taken, []string{"Erste Platte", "Komm heim"}) {
		t.Errorf("names request %+v", n)
	}
	if th.Song.Album != "Zweite Platte" || th.Song.Track != 1 {
		t.Errorf("song %+v", th.Song)
	}
	res := toolResults(e.llm.requests()[1])
	if len(res) != 3 || !strings.Contains(res[0], "Name ideas are on a card") || res[1] != `The song is now on the album "Zweite Platte".` ||
		!strings.HasPrefix(res[2], "NOT DONE: no album title given") {
		t.Errorf("results %q", res)
	}

	e.say(s.ID, "nimm es vom Album")
	th = e.answered(s.ID, store.ItemAssistant, 2)
	if th.Song.Album != "" || th.Song.AlbumID != "" {
		t.Errorf("song %+v", th.Song)
	}
	second := e.llm.requests()[2]
	if msg := second.Messages[len(second.Messages)-1].Text; !strings.Contains(msg, "Album: Zweite Platte\n") {
		t.Errorf("the model is not shown the album:\n%s", msg)
	}
	if res := toolResults(e.llm.requests()[3]); res[0] != "The song is no longer on an album." {
		t.Errorf("result %q", res)
	}
}

func TestArtistProfileReachesTheStudio(t *testing.T) {
	e := newFullEnv(t, script(
		does(call(toolChangeLyrics, `{"instruction":"trauriger"}`), call(toolChangeStyle, `{"instruction":"langsamer"}`),
			call(toolChangeCover, `{"instruction":"dunkler"}`)),
		says("Gemacht."),
	))
	s, _, _ := e.written()
	a := e.artist(s.ID)
	e.cover(s.ID, "Komm heim", store.CoverDone, true)
	e.say(s.ID, "trauriger, langsamer, dunkler")
	e.answered(s.ID, store.ItemAssistant, 1)

	// Each part of the profile goes where it belongs: the voice to the words, the sound to the style, the look
	// to the picture.
	if got := e.studio.lyrics[0].ArtistVoice; got != a.Voice {
		t.Errorf("lyrics request voice %q", got)
	}
	if got := e.studio.styles[0].ArtistSound; got != a.Sound {
		t.Errorf("style request sound %q", got)
	}
	if got := e.studio.coverBriefs()[0].ArtistLook; got != a.Look {
		t.Errorf("cover brief look %q", got)
	}

	// A song without an artist has no profile to pass.
	e2 := newEnv(t, script(does(call(toolChangeLyrics, `{"instruction":"trauriger"}`)), says("Gemacht.")))
	s2, _, _ := e2.written()
	e2.say(s2.ID, "trauriger")
	e2.answered(s2.ID, store.ItemAssistant, 1)
	if got := e2.studio.lyrics[0].ArtistVoice; got != "" {
		t.Errorf("voice %q for a song without an artist", got)
	}
}
