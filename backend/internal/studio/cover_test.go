package studio

import (
	"encoding/base64"
	"errors"
	"strings"
	"testing"

	"github.com/trick77/toolkit/llmwire"

	"github.com/trick77/jamsession/backend/internal/api"
	"github.com/trick77/jamsession/backend/internal/store"
)

const goodPicture = "35mm film photograph, a city bus seen from behind at an empty stop, doors standing open, " +
	"low amber sun from the left, subject in the lower third, muted ochre and slate blue, heavy film grain"

func coverAnswer(t *testing.T, over map[string]any) string {
	fields := map[string]any{
		"summary": "Ein Bus steht mit offenen Türen an einer leeren Haltestelle.",
		"prompt":  goodPicture + `, the title "Komm heim" hand-painted in cream brush script across the top third, no other text`,
		"text":    "title",
	}
	for k, v := range over {
		fields[k] = v
	}
	return answer(t, fields)
}

func TestCoverBrief(t *testing.T) {
	s, llm, runs := newStudio(coverAnswer(t, map[string]any{"summary": " Ein Bus  an der Straße. 🚌"}))
	got, err := s.CoverBrief(t.Context(), CoverBriefRequest{
		SongID: "song1", Title: " Komm  heim ", Artist: "Die Pendler", Lyrics: goodLyrics, StyleSummary: "eher langsam",
		ArtistLook: "Gemalt, viel Blau.", Instruction: "mit einem Bus", Lettering: true, Exclusions: []string{"keine Menschen"},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := api.CoverRequest{
		Summary:   "Ein Bus an der Strasse.",
		Prompt:    goodPicture + `, the title "Komm heim" hand-painted in cream brush script across the top third, no other text`,
		Lettering: "Komm heim",
	}
	if got != want {
		t.Errorf("brief %+v\nwant  %+v", got, want)
	}
	user := llm.lastUser(0)
	for _, w := range []string{
		"Title: Komm heim\nArtist: Die Pendler", "How the song sounds: eher langsam", "The artist's look: Gemalt, viel Blau.",
		"- keine Menschen", goodLyrics, `Lettering: yes, the title "Komm heim".`, "Wish: mit einem Bus",
	} {
		if !strings.Contains(user, w) {
			t.Errorf("request lacks %q:\n%s", w, user)
		}
	}
	if len(runs.runs) != 1 || runs.runs[0].Prompt != PromptCover || runs.runs[0].SongID != "song1" {
		t.Errorf("runs %+v", runs.runs)
	}
}

func TestCoverBrief_lettering(t *testing.T) {
	req := CoverBriefRequest{Title: "Komm heim", Artist: "Die Pendler", Lyrics: goodLyrics, Lettering: true}

	t.Run("the title must stand in the prompt, letter for letter", func(t *testing.T) {
		wrong := coverAnswer(t, map[string]any{"prompt": goodPicture + `, the title "Komm Heim!" in brush script, no other text`})
		s, llm, _ := newStudio(wrong, coverAnswer(t, nil))
		got, err := s.CoverBrief(t.Context(), req)
		if err != nil {
			t.Fatal(err)
		}
		if llm.calls() != 2 {
			t.Fatalf("calls %d, want the answer sent back", llm.calls())
		}
		if back := llm.lastUser(1); !strings.Contains(back, `exactly as "Komm heim", in double quotes`) {
			t.Errorf("the model was not told: %s", back)
		}
		if got.Lettering != "Komm heim" || !strings.Contains(got.Prompt, `"Komm heim"`) {
			t.Errorf("brief %+v", got)
		}

		// A second answer without it is not thrown away: the words are added, so the picture never makes some up.
		s, _, _ = newStudio(wrong, wrong)
		got, err = s.CoverBrief(t.Context(), req)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasSuffix(got.Prompt, `, the words "Komm heim" lettered as part of the artwork, spelt exactly, no other text`) {
			t.Errorf("prompt %q", got.Prompt)
		}
	})

	t.Run("the artist only when the model says the wish asks for it", func(t *testing.T) {
		both := goodPicture + `, the title "Komm heim" in cream brush script across the top, below it "Die Pendler" in small capitals, no other text`
		s, llm, _ := newStudio(coverAnswer(t, map[string]any{"prompt": both, "text": "Title + Artist"}))
		got, err := s.CoverBrief(t.Context(), req)
		if err != nil {
			t.Fatal(err)
		}
		if got.Lettering != "Komm heim\nDie Pendler" || llm.calls() != 1 {
			t.Errorf("lettering %q after %d calls", got.Lettering, llm.calls())
		}

		// Said, but not written into the prompt: sent back for the artist's name.
		s, llm, _ = newStudio(coverAnswer(t, map[string]any{"text": "title+artist"}), coverAnswer(t, map[string]any{"prompt": both, "text": "title+artist"}))
		if _, err = s.CoverBrief(t.Context(), req); err != nil {
			t.Fatal(err)
		}
		if back := llm.lastUser(1); llm.calls() != 2 || !strings.Contains(back, `exactly as "Die Pendler"`) {
			t.Errorf("calls %d, told %q", llm.calls(), back)
		}

		// A song without an artist cannot spell one.
		noArtist := req
		noArtist.Artist = ""
		s, _, _ = newStudio(coverAnswer(t, map[string]any{"text": "title+artist"}))
		if got, err = s.CoverBrief(t.Context(), noArtist); err != nil || got.Lettering != "Komm heim" {
			t.Errorf("lettering %q, err %v", got.Lettering, err)
		}
	})

	t.Run("a new picture spells the title whatever the model says", func(t *testing.T) {
		s, _, _ := newStudio(coverAnswer(t, map[string]any{"text": "none"}))
		got, err := s.CoverBrief(t.Context(), req)
		if err != nil || got.Lettering != "Komm heim" {
			t.Errorf("lettering %q, err %v", got.Lettering, err)
		}
	})

	t.Run("no lettering asked", func(t *testing.T) {
		plain := req
		plain.Lettering = false
		s, llm, _ := newStudio(coverAnswer(t, map[string]any{"prompt": goodPicture, "text": "title"}))
		got, err := s.CoverBrief(t.Context(), plain)
		if err != nil {
			t.Fatal(err)
		}
		if got.Lettering != "" || got.Prompt != goodPicture+", no text, no letters, no logo" {
			t.Errorf("brief %+v", got)
		}
		if user := llm.lastUser(0); !strings.Contains(user, "Lettering: none.") {
			t.Errorf("request:\n%s", user)
		}

		// Said already: not said twice.
		said := goodPicture + ", No text, no letters, no logo"
		s, _, _ = newStudio(coverAnswer(t, map[string]any{"prompt": said}))
		if got, err = s.CoverBrief(t.Context(), plain); err != nil || got.Prompt != said {
			t.Errorf("prompt %q, err %v", got.Prompt, err)
		}
	})

	t.Run("a song without a title has nothing to spell", func(t *testing.T) {
		untitled := req
		untitled.Title = " "
		s, llm, _ := newStudio(coverAnswer(t, map[string]any{"prompt": goodPicture}))
		got, err := s.CoverBrief(t.Context(), untitled)
		if err != nil || got.Lettering != "" || !strings.HasSuffix(got.Prompt, "no logo") {
			t.Errorf("brief %+v, err %v", got, err)
		}
		if user := llm.lastUser(0); !strings.Contains(user, "Lettering: none.") {
			t.Errorf("request:\n%s", user)
		}
	})
}

func TestCoverBrief_edit(t *testing.T) {
	base := &store.Cover{ID: "cover1", Summary: "Ein Bus im Regen.", Lettering: "Komm heim", Read: "Komm heim", Hue: 212}
	req := CoverBriefRequest{Title: "Komm heim", Artist: "Die Pendler", Lyrics: goodLyrics, Instruction: "mach den Himmel dunkler", Base: base}
	change := "make the sky a heavy storm grey, keep everything else unchanged"

	t.Run("only the change, the writing stays", func(t *testing.T) {
		s, llm, _ := newStudio(coverAnswer(t, map[string]any{"prompt": change, "text": "title"}))
		got, err := s.CoverBrief(t.Context(), req)
		if err != nil {
			t.Fatal(err)
		}
		want := api.CoverRequest{BaseID: "cover1", Summary: "Ein Bus steht mit offenen Türen an einer leeren Haltestelle.", Prompt: change, Lettering: "Komm heim"}
		if got != want || llm.calls() != 1 {
			t.Errorf("brief %+v after %d calls\nwant  %+v", got, llm.calls(), want)
		}
		user := llm.lastUser(0)
		for _, w := range []string{"The cover as it is now shows: Ein Bus im Regen.", `It spells: "Komm heim"`, "Change it: mach den Himmel dunkler"} {
			if !strings.Contains(user, w) {
				t.Errorf("request lacks %q:\n%s", w, user)
			}
		}
		if strings.Contains(user, "Wish:") {
			t.Errorf("an edit is asked like a new picture:\n%s", user)
		}
	})

	t.Run("an answer that says nothing of the writing keeps it", func(t *testing.T) {
		s, _, _ := newStudio(coverAnswer(t, map[string]any{"prompt": change, "text": ""}))
		if got, err := s.CoverBrief(t.Context(), req); err != nil || got.Lettering != "Komm heim" {
			t.Errorf("lettering %q, err %v", got.Lettering, err)
		}
		bare := *base
		bare.Lettering, bare.Read = "", ""
		noText := req
		noText.Base = &bare
		s, llm, _ := newStudio(coverAnswer(t, map[string]any{"prompt": change, "text": ""}))
		got, err := s.CoverBrief(t.Context(), noText)
		if err != nil || got.Lettering != "" || got.Prompt != change {
			t.Errorf("brief %+v, err %v", got, err)
		}
		if user := llm.lastUser(0); !strings.Contains(user, "It carries no writing.") {
			t.Errorf("request:\n%s", user)
		}
	})

	t.Run("a new title must be given to the image model", func(t *testing.T) {
		renamed := req
		renamed.Title, renamed.Instruction = "Linie 31", "Titel auf dem Cover anpassen"
		vague := coverAnswer(t, map[string]any{"prompt": "update the lettering to the new title, keep everything else unchanged"})
		exact := coverAnswer(t, map[string]any{"prompt": `replace the lettering with "Linie 31", same place and letterform, keep everything else unchanged`})
		s, llm, _ := newStudio(vague, exact)
		got, err := s.CoverBrief(t.Context(), renamed)
		if err != nil {
			t.Fatal(err)
		}
		if llm.calls() != 2 || got.Lettering != "Linie 31" || got.BaseID != "cover1" || !strings.Contains(got.Prompt, `"Linie 31"`) {
			t.Errorf("brief %+v after %d calls", got, llm.calls())
		}
		s, _, _ = newStudio(vague, vague)
		if got, err = s.CoverBrief(t.Context(), renamed); err != nil ||
			!strings.HasSuffix(got.Prompt, `. Set the lettering to "Linie 31", spelt exactly, in the same place and letterform`) {
			t.Errorf("prompt %q, err %v", got.Prompt, err)
		}
	})

	t.Run("the writing taken off, or put on", func(t *testing.T) {
		s, _, _ := newStudio(coverAnswer(t, map[string]any{"prompt": "remove all lettering, keep everything else unchanged", "text": "none"}))
		got, err := s.CoverBrief(t.Context(), req)
		if err != nil || got.Lettering != "" || strings.Contains(got.Prompt, "no logo") {
			t.Errorf("brief %+v, err %v", got, err)
		}
		bare := *base
		bare.Lettering, bare.Read = "", ""
		add := req
		add.Base = &bare
		s, _, _ = newStudio(coverAnswer(t, map[string]any{"prompt": `add the title "Komm heim" in white capitals at the top`, "text": "title"}))
		if got, err = s.CoverBrief(t.Context(), add); err != nil || got.Lettering != "Komm heim" {
			t.Errorf("brief %+v, err %v", got, err)
		}
	})
}

// A wish that is not about the writing leaves it alone, also on a cover painted before the song was renamed.
func TestCoverBrief_edit_keepsTheWritingOfARenamedSong(t *testing.T) {
	change := "make the sky a heavy storm grey, keep everything else unchanged"
	for name, tc := range map[string]struct {
		base      store.Cover
		artist    string
		text      string
		lettering string
	}{
		"the model says the writing stays":    {store.Cover{Lettering: "Alt", Read: "Alt", Hue: 212}, "", "same", "Alt"},
		"the model says nothing":              {store.Cover{Lettering: "Alt", Read: "Alt", Hue: 212}, "", "", "Alt"},
		"an answer that is none of the known": {store.Cover{Lettering: "Alt", Read: "Alt", Hue: 212}, "", "unchanged", "Alt"},
		"misspelt, but not what was asked":    {store.Cover{Lettering: "Alt", Read: "Atl", Hue: 212}, "", "same", "Alt"},
		"never looked at":                     {store.Cover{Lettering: "Alt", Hue: -1}, "", "same", "Alt"},
		"the artist's name on it too":         {store.Cover{Lettering: "Alt\nDie Pendler", Hue: -1}, "Die Fahrer", "same", "Alt\nDie Pendler"},
		"no writing on it":                    {store.Cover{Hue: 212}, "", "same", ""},
	} {
		t.Run(name, func(t *testing.T) {
			base := tc.base
			base.ID, base.Summary = "cover1", "Ein Bus im Regen."
			s, llm, _ := newStudio(coverAnswer(t, map[string]any{"prompt": change, "text": tc.text}))
			got, err := s.CoverBrief(t.Context(), CoverBriefRequest{
				Title: "Neu", Artist: tc.artist, Lyrics: goodLyrics, Instruction: "mach den Himmel dunkler", Base: &base, Lettering: true,
			})
			if err != nil {
				t.Fatal(err)
			}
			if llm.calls() != 1 {
				t.Errorf("calls %d, want 1: the answer was sent back", llm.calls())
			}
			if got.Lettering != tc.lettering || got.Prompt != change || got.BaseID != "cover1" {
				t.Errorf("brief %+v, want the lettering %q and the prompt as answered", got, tc.lettering)
			}
			if strings.Contains(got.Prompt, "Neu") {
				t.Errorf("the prompt re-letters the cover: %q", got.Prompt)
			}
		})
	}
}

// Writing that is to be put right is given to the image model word for word: it sees only the picture, where the
// words are wrong or not there.
func TestCoverBrief_edit_fixesTheWriting(t *testing.T) {
	vague := "fix the spelling of the lettering, keep everything else unchanged"
	exact := `redo the lettering so that it reads "Komm heim", same place and letterform, keep everything else unchanged`
	appended := vague + `. Set the lettering to "Komm heim", spelt exactly, in the same place and letterform`
	for name, tc := range map[string]struct {
		base  store.Cover
		told  string // what the model is told the cover spells
		quote bool   // whether the words must stand in the prompt
	}{
		"misspelt": {
			store.Cover{Lettering: "Komm heim", Read: "Kom heim", Hue: 30},
			`It should spell: "Komm heim", but really spells: "Kom heim"`, true,
		},
		"missing": {
			store.Cover{Lettering: "Komm heim", Read: "", Hue: 210},
			`It should spell: "Komm heim", but the writing is missing from the picture.`, true,
		},
		"missing, found at hue 0": {
			store.Cover{Lettering: "Komm heim", Read: "", Hue: 0},
			`It should spell: "Komm heim", but the writing is missing from the picture.`, true,
		},
		"never looked at: taken at its word": {
			store.Cover{Lettering: "Komm heim", Read: "", Hue: -1},
			`It spells: "Komm heim"`, false,
		},
		"read as it should": {
			store.Cover{Lettering: "Komm heim", Read: "Komm heim", Hue: 30},
			`It spells: "Komm heim"`, false,
		},
		"read in capitals and spaced out": {
			store.Cover{Lettering: "Komm heim", Read: "KOMM  HEIM", Hue: 30},
			`It spells: "Komm heim"`, false,
		},
	} {
		t.Run(name, func(t *testing.T) {
			base := tc.base
			base.ID, base.Summary = "cover1", "Ein Bus im Regen."
			req := CoverBriefRequest{Title: "Komm heim", Lyrics: goodLyrics, Instruction: "Schrift korrigieren", Base: &base}

			// Twice vague: where the words are needed the first answer goes back and the second gets them added.
			s, llm, _ := newStudio(coverAnswer(t, map[string]any{"prompt": vague}), coverAnswer(t, map[string]any{"prompt": vague}))
			got, err := s.CoverBrief(t.Context(), req)
			if err != nil {
				t.Fatal(err)
			}
			if user := llm.lastUser(0); !strings.Contains(user, tc.told+"\n") {
				t.Errorf("request lacks %q:\n%s", tc.told, user)
			}
			if got.Lettering != "Komm heim" || got.BaseID != "cover1" {
				t.Errorf("brief %+v", got)
			}
			if !tc.quote {
				if llm.calls() != 1 || got.Prompt != vague {
					t.Errorf("prompt %q after %d calls, want it as answered", got.Prompt, llm.calls())
				}
				return
			}
			if llm.calls() != 2 || got.Prompt != appended {
				t.Errorf("prompt %q after %d calls\nwant   %q after 2", got.Prompt, llm.calls(), appended)
			}
			if back := llm.lastUser(1); !strings.Contains(back, `exactly as "Komm heim", in double quotes`) {
				t.Errorf("the model was not told: %s", back)
			}

			// Given at once, the words are taken as they stand.
			s, llm, _ = newStudio(coverAnswer(t, map[string]any{"prompt": exact}))
			if got, err = s.CoverBrief(t.Context(), req); err != nil || got.Prompt != exact || llm.calls() != 1 {
				t.Errorf("prompt %q after %d calls, err %v", got.Prompt, llm.calls(), err)
			}
		})
	}

	t.Run("writing where none was meant is shown", func(t *testing.T) {
		base := store.Cover{ID: "cover1", Summary: "Ein Bus im Regen.", Read: "Xqzt", Hue: 30}
		s, llm, _ := newStudio(coverAnswer(t, map[string]any{"prompt": "remove all lettering, keep everything else unchanged", "text": "none"}))
		got, err := s.CoverBrief(t.Context(), CoverBriefRequest{Title: "Komm heim", Instruction: "Schrift weg", Base: &base})
		if err != nil || got.Lettering != "" {
			t.Errorf("brief %+v, err %v", got, err)
		}
		if user := llm.lastUser(0); !strings.Contains(user, `It was meant to carry no writing, but really spells: "Xqzt"`) {
			t.Errorf("request:\n%s", user)
		}
	})
}

func TestCoverBrief_errors(t *testing.T) {
	s, llm, _ := newStudio()
	if _, err := s.CoverBrief(t.Context(), CoverBriefRequest{}); err == nil {
		t.Error("a brief for nothing was accepted")
	}
	if _, err := s.CoverBrief(t.Context(), CoverBriefRequest{Title: "Komm heim", Base: &store.Cover{ID: "c"}, Instruction: " "}); err == nil {
		t.Error("an edit without a change was accepted")
	}
	if llm.calls() != 0 {
		t.Errorf("calls %d, want 0", llm.calls())
	}
	for name, over := range map[string]map[string]any{
		"no summary":      {"summary": ""},
		"no prompt":       {"prompt": "a bus"},
		"an endless one":  {"prompt": strings.Repeat(goodPicture+", ", 12)},
		"not even a JSON": nil,
	} {
		a := coverAnswer(t, over)
		if over == nil {
			a = "Here is a lovely cover idea."
		}
		s, llm, _ := newStudio(a, a)
		if _, err := s.CoverBrief(t.Context(), CoverBriefRequest{Title: "Komm heim", Lyrics: goodLyrics, Lettering: true}); err == nil {
			t.Errorf("%s: no error", name)
		}
		if llm.calls() != 2 {
			t.Errorf("%s: calls %d, want 2", name, llm.calls())
		}
	}
}

func TestLook(t *testing.T) {
	img := []byte{0xff, 0xd8, 0xff, 0xe0, 1, 2, 3}
	s, llm, runs := newStudio(`{"text":" KOMM   HEIM ","hue":212.4}`)
	read, hue, err := s.Look(t.Context(), "song1", img, "image/png", "Komm heim")
	if err != nil {
		t.Fatal(err)
	}
	// The same words in capitals are the lettering, not a misspelling of it.
	if read != "Komm heim" || hue != 212 {
		t.Errorf("read %q, hue %d", read, hue)
	}
	msgs := llm.reqs[0].Messages
	if len(msgs) != 2 || msgs[0].Role != llmwire.RoleSystem || msgs[1].Role != llmwire.RoleUser || len(msgs[1].Parts) != 2 {
		t.Fatalf("request %+v", msgs)
	}
	text, picture := msgs[1].Parts[0], msgs[1].Parts[1]
	if text.Kind != llmwire.PartText || !strings.Contains(text.Text, `meant to spell: "Komm heim"`) {
		t.Errorf("text part %+v", text)
	}
	if want := "data:image/png;base64," + base64.StdEncoding.EncodeToString(img); picture.Kind != llmwire.PartImage || picture.URL != want {
		t.Errorf("image part %+v, want %s", picture, want)
	}
	if len(runs.runs) != 1 || runs.runs[0].Prompt != PromptLook || runs.runs[0].SongID != "song1" || runs.runs[0].Role != RoleWrite {
		t.Errorf("runs %+v", runs.runs)
	}

	for name, tc := range map[string]struct {
		answers   []string
		lettering string
		read      string
		hue       int
	}{
		"a misspelling is reported as read":  {[]string{`{"text":"Kom heim","hue":30}`}, "Komm heim", "Kom heim", 30},
		"two lines read as one":              {[]string{`{"text":"KOMM HEIM\nDie Pendler","hue":30}`}, "Komm heim\nDie Pendler", "Komm heim\nDie Pendler", 30},
		"writing where none was meant":       {[]string{`{"text":"Xqzt","hue":30}`}, "", "Xqzt", 30},
		"no writing, as meant":               {[]string{`{"text":"","hue":"88"}`}, "", "", 88},
		"no writing where some was meant":    {[]string{`{"text":"","hue":0}`}, "Komm heim", "", 0},
		"360 is red again":                   {[]string{`{"text":"","hue":360}`}, "", "", 0},
		"past the wheel":                     {[]string{`{"text":"","hue":400}`}, "", "", 40},
		"below it":                           {[]string{`{"text":"","hue":-30}`}, "", "", 330},
		"rounded up to the top":              {[]string{`{"text":"","hue":359.7}`}, "", "", 0},
		"no hue: asked again":                {[]string{`{"text":"Komm heim"}`, `{"text":"Komm heim","hue":12}`}, "Komm heim", "Komm heim", 12},
		"not a number: asked again":          {[]string{`{"text":"","hue":"blue"}`, `{"text":"","hue":240}`}, "", "", 240},
		"prose around the answer is no harm": {[]string{"Sure:\n```json\n{\"text\":\"\",\"hue\":5}\n```"}, "", "", 5},
	} {
		t.Run(name, func(t *testing.T) {
			s, llm, _ := newStudio(tc.answers...)
			read, hue, err := s.Look(t.Context(), "", img, "", tc.lettering)
			if err != nil {
				t.Fatal(err)
			}
			if read != tc.read || hue != tc.hue {
				t.Errorf("read %q hue %d, want %q %d", read, hue, tc.read, tc.hue)
			}
			if llm.calls() != len(tc.answers) {
				t.Errorf("calls %d, want %d", llm.calls(), len(tc.answers))
			}
			if url := llm.reqs[0].Messages[1].Parts[1].URL; !strings.HasPrefix(url, "data:image/jpeg;base64,") {
				t.Errorf("a picture of no stated kind is sent as %q", url[:30])
			}
		})
	}

	s, llm, _ = newStudio(`{"text":""}`, `{"text":""}`)
	if _, _, err := s.Look(t.Context(), "", img, "image/png", ""); err == nil {
		t.Error("an answer without a hue was accepted twice")
	}
	if _, _, err := s.Look(t.Context(), "", nil, "image/png", ""); err == nil || llm.calls() != 2 {
		t.Errorf("no picture: err %v, calls %d", err, llm.calls())
	}
	llm.err = errors.New("upstream down")
	if _, _, err := s.Look(t.Context(), "", img, "image/png", ""); err == nil || !strings.Contains(err.Error(), "upstream down") {
		t.Errorf("err %v", err)
	}
}

// The look is the one request with a picture in it; the registry must let it through for the writing model.
func TestLook_passesTheRegistry(t *testing.T) {
	llm := &fakeLLM{answers: []string{`{"text":"","hue":10}`}}
	s := New(llm, "claude-fable-5-2", &fakeRuns{}, nil)
	if _, _, err := s.Look(t.Context(), "", []byte{1, 2, 3}, "image/png", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := llmwire.New(llmwire.Config{}).Validate(llm.reqs[0]); err != nil {
		t.Errorf("the registry refuses the request: %v", err)
	}
}
