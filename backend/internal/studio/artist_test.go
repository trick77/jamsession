package studio

import (
	"strings"
	"testing"

	"github.com/trick77/jamsession/backend/internal/store"
)

var theArtist = store.Artist{
	ID:     "artist1",
	Name:   "Die Pendler",
	Sound:  "Warme Frauenstimme über gezupfter Gitarre.  Eher langsam.",
	Look:   "",
	Voice:  "Erzählt in der Ich-Form vom Unterwegssein.",
	Proven: "Refrain mit Chor\nlangsame Strophen",
	Hue:    -1,
}

func TestArtistProfile(t *testing.T) {
	s, llm, runs := newStudio(answer(t, map[string]any{
		"look": " Gemalt, in warmem Orange und Ocker.\nOft eine Straße im Abendlicht. 🎨 ",
		"hue":  28.4,
	}))
	got, err := s.ArtistProfile(t.Context(), ArtistRequest{Artist: theArtist, Text: "die Cover sollen gemalt sein, in Orange", Songs: []string{"Komm heim", " ", "Linie 31"}})
	if err != nil {
		t.Fatal(err)
	}
	// What the person did not mention stays word for word, the doubled space included.
	want := theArtist
	want.Look, want.Hue = "Gemalt, in warmem Orange und Ocker. Oft eine Strasse im Abendlicht.", 28
	if got != want {
		t.Errorf("profile %+v\nwant    %+v", got, want)
	}
	user := llm.lastUser(0)
	for _, w := range []string{
		"name: Die Pendler", "sound: Warme Frauenstimme", "look: (none)", "proven:\n- Refrain mit Chor\n- langsame Strophen",
		"hue: none chosen", "Their songs:\n- Komm heim\n- Linie 31", "The owner says: die Cover sollen gemalt sein, in Orange",
	} {
		if !strings.Contains(user, w) {
			t.Errorf("request lacks %q:\n%s", w, user)
		}
	}
	// The call belongs to no song.
	if len(runs.runs) != 1 || runs.runs[0].Prompt != PromptArtist || runs.runs[0].SongID != "" || runs.runs[0].Role != RoleWrite {
		t.Errorf("runs %+v", runs.runs)
	}
}

func TestArtistProfile_parts(t *testing.T) {
	coloured := theArtist
	coloured.Hue = 200
	for name, tc := range map[string]struct {
		from   store.Artist
		answer map[string]any
		want   func(a *store.Artist)
	}{
		"renamed": {
			from:   theArtist,
			answer: map[string]any{"name": ` "Die Spätpendler" `},
			want:   func(a *store.Artist) { a.Name = "Die Spätpendler" },
		},
		"a part taken away": {
			from:   theArtist,
			answer: map[string]any{"voice": "", "name": ""},
			want:   func(a *store.Artist) { a.Voice = "" },
		},
		"notes as a list, with their markers": {
			from:   theArtist,
			answer: map[string]any{"proven": []string{"- Refrain mit Chor", "• kurze Strophen ", "", "* Schluß ohne Schlagzeug"}},
			want:   func(a *store.Artist) { a.Proven = "Refrain mit Chor\nkurze Strophen\nSchluss ohne Schlagzeug" },
		},
		"null is a part left out": {
			from:   theArtist,
			answer: map[string]any{"sound": nil, "voice": nil, "proven": nil, "hue": nil, "name": "Die Pendler", "look": "Blau."},
			want:   func(a *store.Artist) { a.Look = "Blau." },
		},
		"a hue past the wheel": {
			from:   theArtist,
			answer: map[string]any{"look": "Alles in Blau.", "hue": "580"},
			want:   func(a *store.Artist) { a.Look, a.Hue = "Alles in Blau.", 220 },
		},
		"no colour named: the one there is stays": {
			from:   coloured,
			answer: map[string]any{"sound": "Rauer Gesang, viel Gitarre.", "hue": -1},
			want:   func(a *store.Artist) { a.Sound = "Rauer Gesang, viel Gitarre." },
		},
	} {
		t.Run(name, func(t *testing.T) {
			s, llm, _ := newStudio(answer(t, tc.answer))
			got, err := s.ArtistProfile(t.Context(), ArtistRequest{Artist: tc.from, Text: "ändere das"})
			if err != nil {
				t.Fatal(err)
			}
			want := tc.from
			tc.want(&want)
			if got != want || llm.calls() != 1 {
				t.Errorf("profile %+v after %d calls\nwant    %+v", got, llm.calls(), want)
			}
		})
	}
}

func TestArtistProfile_nothingChanged(t *testing.T) {
	same := answer(t, map[string]any{"voice": theArtist.Voice, "name": theArtist.Name})
	s, llm, _ := newStudio(same, answer(t, map[string]any{"sound": "Rauer Gesang."}))
	got, err := s.ArtistProfile(t.Context(), ArtistRequest{Artist: theArtist, Text: "klingt rauer"})
	if err != nil {
		t.Fatal(err)
	}
	if llm.calls() != 2 || got.Sound != "Rauer Gesang." {
		t.Errorf("sound %q after %d calls: an answer that changes nothing is sent back once", got.Sound, llm.calls())
	}
	if back := llm.lastUser(1); !strings.Contains(back, "changes nothing") {
		t.Errorf("the model was not told: %s", back)
	}

	// Twice nothing: what was said had nothing for the profile, and that is no error.
	s, llm, _ = newStudio("{}", "{}")
	got, err = s.ArtistProfile(t.Context(), ArtistRequest{Artist: theArtist, Text: "hallo"})
	if err != nil || got != theArtist || llm.calls() != 2 {
		t.Errorf("profile %+v, err %v, calls %d", got, err, llm.calls())
	}

	s, llm, _ = newStudio()
	if _, err := s.ArtistProfile(t.Context(), ArtistRequest{Artist: theArtist, Text: " "}); err == nil || llm.calls() != 0 {
		t.Errorf("nothing said: err %v, calls %d", err, llm.calls())
	}
	s, _, _ = newStudio("no JSON", "still none")
	if _, err := s.ArtistProfile(t.Context(), ArtistRequest{Artist: theArtist, Text: "rauer"}); err == nil {
		t.Error("no error for an answer that is no JSON")
	}
}
