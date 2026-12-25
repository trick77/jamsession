package studio

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/trick77/toolkit/llmwire"

	"github.com/trick77/jamsession/backend/internal/store"
)

// fakeLLM answers from a script, one answer per call, and keeps what it was asked.
type fakeLLM struct {
	mu      sync.Mutex
	answers []string
	reqs    []llmwire.ChatRequest
	err     error
}

func (f *fakeLLM) Chat(_ context.Context, req llmwire.ChatRequest) (*llmwire.ChatResponse, []llmwire.Warning, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reqs = append(f.reqs, req)
	if f.err != nil {
		return nil, nil, f.err
	}
	if len(f.answers) == 0 {
		return nil, nil, errors.New("fake: script exhausted")
	}
	answer := f.answers[0]
	f.answers = f.answers[1:]
	in, out := int64(120), int64(45)
	resp := &llmwire.ChatResponse{Content: answer}
	resp.Usage.Input.Total, resp.Usage.Output.Total = &in, &out
	resp.Usage.Cost.NanoUSD = 2500
	return resp, nil, nil
}

func (f *fakeLLM) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.reqs)
}

// lastUser is the last user message of call n.
func (f *fakeLLM) lastUser(n int) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	msgs := f.reqs[n].Messages
	return msgs[len(msgs)-1].Text
}

type fakeRuns struct {
	mu   sync.Mutex
	runs []store.Run
	err  error
}

func (f *fakeRuns) AddRun(_ context.Context, r store.Run) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.runs = append(f.runs, r)
	return f.err
}

func newStudio(answers ...string) (*Studio, *fakeLLM, *fakeRuns) {
	llm, runs := &fakeLLM{answers: answers}, &fakeRuns{}
	return New(llm, "writer-model", runs, slog.New(slog.DiscardHandler)), llm, runs
}

func answer(t *testing.T, fields map[string]any) string {
	t.Helper()
	raw, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

const goodLyrics = "[Verse 1 - Soft Female Vocal, Piano Only]\nDer Bus fährt ohne mich\nIch steh im Regen da\n\n" +
	"[Chorus - Full Band]\nKomm heim, komm heim\nDie Tür steht offen"

const goodCaption = "Indie folk with chamber pop strings, soft female vocal, fingerpicked acoustic guitar, " +
	"upright bass, brushed drums, warm and unhurried, builds to a full final chorus, wide spacious mix"

func draftAnswer(t *testing.T, over map[string]any) string {
	fields := map[string]any{
		"titles":   []string{"Komm heim", "Die offene Tür", "Linie 31"},
		"language": "de",
		"lyrics":   goodLyrics,
		"summary":  "eher langsam, in Moll, warme Frauenstimme, gezupfte Gitarre",
		"caption":  goodCaption,
		"bpm":      0, "keyscale": "", "beats": 0, "seconds": 0,
		"avoid": []string{},
	}
	for k, v := range over {
		fields[k] = v
	}
	return answer(t, fields)
}

func TestDraft(t *testing.T) {
	messy := "```\n**Verse 1**\n1. Der Bus fährt ohne mich 🚌\n2. Ich weiß, es   ist spät\n*guitar solo*\n" +
		"Chorus:\n3. Komm heim, komm heim\n[Bridge: Whispered] 4. Nur ein Wort\n\n\n\n[Outro – Piano Fades Out]\n```"
	s, llm, runs := newStudio("Here you go:\n```json\n" + draftAnswer(t, map[string]any{
		"titles":   []string{" \"Komm heim\" ", "Linie 31", "komm HEIM", "Straße", "Fünfter"},
		"language": "DE-ch",
		"lyrics":   messy,
		"caption":  "  " + goodCaption + ", at 96 BPM, in A minor, 3/4 time [Chorus]\n",
		"genre":    ` "Indie Folk" `,
		"bpm":      "0", "keyscale": "Bb major", "beats": 3, "seconds": 12,
	}) + "\n```")

	d, err := s.Draft(t.Context(), DraftRequest{SongID: "song1", Idea: "ein Lied übers Heimkommen", Taken: []string{"LINIE 31"}})
	if err != nil {
		t.Fatal(err)
	}
	wantLyrics := "[Verse 1]\nDer Bus fährt ohne mich\nIch weiss, es ist spät\n\n[Chorus]\nKomm heim, komm heim\n\n" +
		"[Bridge - Whispered]\nNur ein Wort\n\n[Outro - Piano Fades Out]"
	if d.Lyrics != wantLyrics {
		t.Errorf("lyrics:\n%s\nwant:\n%s", d.Lyrics, wantLyrics)
	}
	if got, want := strings.Join(d.Titles, "|"), "Komm heim|Strasse|Fünfter"; got != want {
		t.Errorf("titles %q, want %q", got, want)
	}
	if d.Language != "de" {
		t.Errorf("language %q", d.Language)
	}
	if d.Style.Caption != goodCaption {
		t.Errorf("caption %q, want the value words and the tag gone", d.Style.Caption)
	}
	if d.Style.Genre != "Indie Folk" || d.Style.BPM != 96 || d.Style.Keyscale != "B♭ major" || d.Style.Beats != 3 || d.Style.Seconds != 30 {
		t.Errorf("values %+v", d.Style)
	}
	if llm.calls() != 1 {
		t.Fatalf("calls %d, want 1", llm.calls())
	}
	if len(runs.runs) != 1 {
		t.Fatalf("runs %d, want 1", len(runs.runs))
	}
	r := runs.runs[0]
	if r.SongID != "song1" || r.Role != RoleWrite || r.Model != "writer-model" || r.Prompt != PromptDraft ||
		r.InputTokens != 120 || r.OutputTokens != 45 || r.CostNanoUSD != 2500 {
		t.Errorf("run %+v", r)
	}
	if user := llm.lastUser(0); !strings.Contains(user, "- LINIE 31") || !strings.Contains(user, "ein Lied übers Heimkommen") {
		t.Errorf("request does not carry the idea and the taken titles:\n%s", user)
	}
}

func TestDraft_exclusionsNeverNegativeInCaption(t *testing.T) {
	exclusions := []string{"kein Autotune", "keine Trap-Hi-Hats"}
	lyrics := "[Verse 1 - No Autotune, Piano Only]\nEine Zeile\n\n[Chorus - Trap Hi-Hats, Full Band]\nNoch eine"

	t.Run("sent back, then cut", func(t *testing.T) {
		first := draftAnswer(t, map[string]any{
			"lyrics":  lyrics,
			"caption": "Indie pop, natural dry female vocal, no autotune, acoustic drum kit, warm and close",
			"avoid":   []string{"autotune", "trap hi-hats"},
		})
		second := draftAnswer(t, map[string]any{
			"lyrics":  lyrics,
			"caption": "Indie pop, natural dry female vocal. Without auto-tune, trap hi hats. Acoustic drum kit, warm and close",
			"avoid":   []string{"auto-tune", "trap hi-hats"},
		})
		s, llm, runs := newStudio(first, second)
		d, err := s.Draft(t.Context(), DraftRequest{Idea: "x", Exclusions: exclusions})
		if err != nil {
			t.Fatal(err)
		}
		if llm.calls() != 2 || len(runs.runs) != 2 {
			t.Fatalf("calls %d, runs %d, want 2 and 2", llm.calls(), len(runs.runs))
		}
		if back := llm.lastUser(1); !strings.Contains(back, "no autotune") || !strings.Contains(back, "positive opposite") {
			t.Errorf("the model was not told what to fix: %s", back)
		}
		want := "Indie pop, natural dry female vocal. Acoustic drum kit, warm and close"
		if d.Style.Caption != want {
			t.Errorf("caption %q, want %q", d.Style.Caption, want)
		}
		wantLyrics := "[Verse 1 - Piano Only]\nEine Zeile\n\n[Chorus - Full Band]\nNoch eine"
		if d.Lyrics != wantLyrics {
			t.Errorf("lyrics:\n%s\nwant:\n%s", d.Lyrics, wantLyrics)
		}
		if user := llm.lastUser(0); !strings.Contains(user, "- kein Autotune") || !strings.Contains(user, "- keine Trap-Hi-Hats") {
			t.Errorf("request does not carry the exclusions:\n%s", user)
		}
	})

	t.Run("rephrased at once", func(t *testing.T) {
		s, llm, _ := newStudio(draftAnswer(t, map[string]any{
			"caption": "Indie pop, natural dry female vocal, acoustic drum kit, warm and close",
			"avoid":   []string{"autotune", "trap hi-hats"},
		}))
		d, err := s.Draft(t.Context(), DraftRequest{Idea: "x", Exclusions: exclusions})
		if err != nil {
			t.Fatal(err)
		}
		if llm.calls() != 1 {
			t.Errorf("calls %d, want 1", llm.calls())
		}
		if d.Style.Caption != "Indie pop, natural dry female vocal, acoustic drum kit, warm and close" {
			t.Errorf("caption %q", d.Style.Caption)
		}
	})

	t.Run("excluded thing named without a negative", func(t *testing.T) {
		caption := "Trap, autotuned male vocal, rolling trap hi-hats, 808 bass, dark and slow"
		s, _, _ := newStudio(draftAnswer(t, map[string]any{"caption": caption}), draftAnswer(t, map[string]any{"caption": caption}))
		d, err := s.Draft(t.Context(), DraftRequest{Idea: "x", Exclusions: exclusions})
		if err != nil {
			t.Fatal(err)
		}
		if want := "Trap, 808 bass, dark and slow"; d.Style.Caption != want {
			t.Errorf("caption %q, want %q", d.Style.Caption, want)
		}
	})

	t.Run("nothing left", func(t *testing.T) {
		caption := "no autotune, no trap hi-hats"
		s, _, _ := newStudio(draftAnswer(t, map[string]any{"caption": caption}), draftAnswer(t, map[string]any{"caption": caption}))
		if _, err := s.Draft(t.Context(), DraftRequest{Idea: "x", Exclusions: exclusions}); err == nil {
			t.Error("a caption of negatives only was accepted")
		}
	})
}

func section(n int) string {
	return "[Verse 1]\n" + strings.TrimSpace(strings.Repeat("la la la la\n", n/12))
}

func TestDraft_limit(t *testing.T) {
	long := strings.Repeat("warm analog tape saturation, ", 30) // 870 characters

	t.Run("caption shortened, lyrics whole", func(t *testing.T) {
		lyrics := section(3700)
		s, _, _ := newStudio(draftAnswer(t, map[string]any{"lyrics": lyrics, "caption": goodCaption + ", " + long}))
		d, err := s.Draft(t.Context(), DraftRequest{Idea: "x"})
		if err != nil {
			t.Fatal(err)
		}
		if d.Lyrics != lyrics {
			t.Error("the lyrics were changed")
		}
		total := utf8.RuneCountInString(d.Lyrics) + utf8.RuneCountInString(d.Style.Caption)
		if total > Limit {
			t.Errorf("caption and lyrics are %d characters, limit %d", total, Limit)
		}
		if !strings.HasPrefix(d.Style.Caption, goodCaption) || strings.HasSuffix(d.Style.Caption, ",") {
			t.Errorf("caption cut badly: %q", d.Style.Caption)
		}
	})

	t.Run("caption capped on its own", func(t *testing.T) {
		s, _, _ := newStudio(draftAnswer(t, map[string]any{"caption": goodCaption + ", " + long}))
		d, err := s.Draft(t.Context(), DraftRequest{Idea: "x"})
		if err != nil {
			t.Fatal(err)
		}
		if n := utf8.RuneCountInString(d.Style.Caption); n > captionMax {
			t.Errorf("caption has %d characters", n)
		}
	})

	t.Run("lyrics too long: retried, then a clear error", func(t *testing.T) {
		lyrics := section(4200)
		s, llm, _ := newStudio(draftAnswer(t, map[string]any{"lyrics": lyrics}), draftAnswer(t, map[string]any{"lyrics": lyrics}))
		_, err := s.Draft(t.Context(), DraftRequest{Idea: "x"})
		if !errors.Is(err, ErrLyricsTooLong) {
			t.Fatalf("err %v, want ErrLyricsTooLong", err)
		}
		if llm.calls() != 2 {
			t.Errorf("calls %d, want 2", llm.calls())
		}
		if back := llm.lastUser(1); !strings.Contains(back, "too long") {
			t.Errorf("the model was not told: %s", back)
		}
	})

	t.Run("lyrics too long once", func(t *testing.T) {
		s, _, _ := newStudio(draftAnswer(t, map[string]any{"lyrics": section(4200)}), draftAnswer(t, nil))
		d, err := s.Draft(t.Context(), DraftRequest{Idea: "x"})
		if err != nil || d.Lyrics != goodLyrics {
			t.Fatalf("err %v, lyrics %q", err, d.Lyrics)
		}
	})
}

func TestFit(t *testing.T) {
	if got, err := Fit(" short caption ", "words"); err != nil || got != "short caption" {
		t.Errorf("Fit = %q, %v", got, err)
	}
	// Room for less than the floor, though the caption would need it.
	caption := strings.Repeat("soft piano, ", 20) // 240 characters
	if _, err := Fit(caption, strings.Repeat("x", Limit-100)); !errors.Is(err, ErrLyricsTooLong) {
		t.Errorf("err %v, want ErrLyricsTooLong", err)
	}
	// A caption below the floor that fits whole is fine however little room is left.
	if got, err := Fit("lo-fi piano", strings.Repeat("x", Limit-20)); err != nil || got != "lo-fi piano" {
		t.Errorf("Fit = %q, %v", got, err)
	}
	got, err := Fit(caption, strings.Repeat("x", Limit-200))
	if err != nil {
		t.Fatal(err)
	}
	if n := utf8.RuneCountInString(got); n > 200 || n < 180 || strings.HasSuffix(got, ",") || !strings.HasSuffix(got, "soft piano") {
		t.Errorf("shortened to %d characters: %q", n, got)
	}
}

func TestShorten(t *testing.T) {
	for _, tc := range []struct {
		in   string
		n    int
		want string
	}{
		{"one, two, three", 100, "one, two, three"},
		{"one, two, three", 9, "one, two"},
		{"one, two, three", 8, "one, two"},
		{"First part. Second part here", 14, "First part"},
		{"no separators here at all", 14, "no separators"},
		{"unbreakableword", 5, "unbre"},
		{"grüne Töne, mehr", 10, "grüne Töne"},
	} {
		if got := shorten(tc.in, tc.n); got != tc.want {
			t.Errorf("shorten(%q, %d) = %q, want %q", tc.in, tc.n, got, tc.want)
		}
	}
}

func TestAsk_malformedRetriedOnce(t *testing.T) {
	t.Run("second answer good", func(t *testing.T) {
		s, llm, runs := newStudio("I'm sorry, here are some thoughts instead.", draftAnswer(t, nil))
		d, err := s.Draft(t.Context(), DraftRequest{Idea: "x"})
		if err != nil {
			t.Fatal(err)
		}
		if d.Lyrics != goodLyrics {
			t.Errorf("lyrics %q", d.Lyrics)
		}
		if llm.calls() != 2 || len(runs.runs) != 2 {
			t.Errorf("calls %d, runs %d, want 2 and 2", llm.calls(), len(runs.runs))
		}
		msgs := llm.reqs[1].Messages
		if len(msgs) != 4 || msgs[2].Role != llmwire.RoleAssistant || !strings.Contains(msgs[3].Text, "no JSON object") {
			t.Errorf("the second request does not carry the refused answer and the reason: %+v", msgs)
		}
	})
	t.Run("both bad", func(t *testing.T) {
		s, llm, _ := newStudio(`{"lyrics": 7`, `{"titles": "not a list"}`)
		if _, err := s.Draft(t.Context(), DraftRequest{Idea: "x"}); err == nil {
			t.Fatal("no error")
		}
		if llm.calls() != 2 {
			t.Errorf("calls %d, want exactly 2", llm.calls())
		}
	})
	t.Run("missing parts", func(t *testing.T) {
		for name, over := range map[string]map[string]any{
			"no lyrics":  {"lyrics": ""},
			"no tags":    {"lyrics": "just a line\nand another"},
			"no caption": {"caption": ""},
			"no summary": {"summary": " "},
		} {
			s, llm, _ := newStudio(draftAnswer(t, over), draftAnswer(t, over))
			if _, err := s.Draft(t.Context(), DraftRequest{Idea: "x"}); err == nil {
				t.Errorf("%s: no error", name)
			}
			if llm.calls() != 2 {
				t.Errorf("%s: calls %d, want 2", name, llm.calls())
			}
		}
	})
}

func TestDraft_errors(t *testing.T) {
	s, llm, runs := newStudio()
	if _, err := s.Draft(t.Context(), DraftRequest{Idea: "  "}); err == nil {
		t.Error("an empty idea was accepted")
	}
	if llm.calls() != 0 {
		t.Errorf("calls %d, want 0", llm.calls())
	}
	llm.err = errors.New("upstream down")
	if _, err := s.Draft(t.Context(), DraftRequest{Said: "ein Lied"}); err == nil || !strings.Contains(err.Error(), "upstream down") {
		t.Errorf("err %v", err)
	}
	if len(runs.runs) != 0 {
		t.Errorf("a failed call was recorded: %+v", runs.runs)
	}
}

func TestRunsFailureDoesNotFailTheWork(t *testing.T) {
	s, _, runs := newStudio(draftAnswer(t, nil))
	runs.err = errors.New("disk full")
	if _, err := s.Draft(t.Context(), DraftRequest{Idea: "x"}); err != nil {
		t.Fatal(err)
	}
}

func TestRewriteLyrics(t *testing.T) {
	s, llm, runs := newStudio(answer(t, map[string]any{
		"lyrics":   []string{"[Verse 1 - Soft Female Vocal, Piano Only]", "Der Zug fährt ohne mich", "Ich steh im Regen da"},
		"language": "",
	}))
	out, err := s.RewriteLyrics(t.Context(), LyricsRequest{
		SongID: "song1", Lyrics: goodLyrics, Language: "de", Instruction: "Zug statt Bus",
		Lines: []int{1, 4, 99, 0}, Style: store.Style{Caption: goodCaption}, Exclusions: []string{"keine englischen Wörter"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := "[Verse 1 - Soft Female Vocal, Piano Only]\nDer Zug fährt ohne mich\nIch steh im Regen da"; out.Body != want {
		t.Errorf("body %q", out.Body)
	}
	if out.Language != "de" {
		t.Errorf("language %q, want the old one kept", out.Language)
	}
	user := llm.lastUser(0)
	for _, want := range []string{
		`- line 1: "Der Bus fährt ohne mich"`, `- line 4: "Die Tür steht offen"`, "Instruction: Zug statt Bus",
		"- keine englischen Wörter", goodCaption, goodLyrics,
	} {
		if !strings.Contains(user, want) {
			t.Errorf("request lacks %q:\n%s", want, user)
		}
	}
	if strings.Contains(user, "line 99") || strings.Contains(user, "line 0") {
		t.Errorf("marks outside the text reached the model:\n%s", user)
	}
	if len(runs.runs) != 1 || runs.runs[0].Prompt != PromptLyrics || runs.runs[0].Role != RoleWrite {
		t.Errorf("runs %+v", runs.runs)
	}

	if _, err := s.RewriteLyrics(t.Context(), LyricsRequest{Lyrics: " "}); err == nil {
		t.Error("empty lyrics were accepted")
	}
}

func TestRewriteLyrics_noMarksNoBlock(t *testing.T) {
	s, llm, _ := newStudio(answer(t, map[string]any{"lyrics": goodLyrics, "language": "en"}))
	out, err := s.RewriteLyrics(t.Context(), LyricsRequest{Lyrics: goodLyrics, Language: "de", Instruction: "auf Englisch"})
	if err != nil {
		t.Fatal(err)
	}
	if out.Language != "en" {
		t.Errorf("language %q", out.Language)
	}
	if strings.Contains(llm.lastUser(0), "Marked lines") {
		t.Error("a marks block without marks")
	}
}

func TestChangeStyle(t *testing.T) {
	s, llm, runs := newStudio(answer(t, map[string]any{
		"summary": "langsam, in Moll, warme Frauenstimme, Klavier ß",
		"caption": "Slow piano ballad, soft female vocal, felt piano, warm and close, intimate dry mix",
		"bpm":     72.0, "keyscale": "f# MINOR", "beats": 5, "seconds": 900,
	}))
	cur := store.Style{Summary: "eher schnell", Caption: goodCaption, BPM: 120, Keyscale: "A minor", Beats: 4}
	out, err := s.ChangeStyle(t.Context(), StyleRequest{SongID: "song1", Style: cur, Instruction: "langsamer, mit Klavier", Lyrics: goodLyrics})
	if err != nil {
		t.Fatal(err)
	}
	want := store.Style{
		Summary: "langsam, in Moll, warme Frauenstimme, Klavier ss",
		Caption: "Slow piano ballad, soft female vocal, felt piano, warm and close, intimate dry mix",
		BPM:     72, Keyscale: "F# minor", Beats: 0, Seconds: 600,
	}
	if out != want {
		t.Errorf("style %+v\nwant  %+v", out, want)
	}
	user := llm.lastUser(0)
	for _, w := range []string{"bpm: 120", `keyscale: "A minor"`, "beats: 4", goodCaption, "Instruction: langsamer, mit Klavier", "eher schnell"} {
		if !strings.Contains(user, w) {
			t.Errorf("request lacks %q:\n%s", w, user)
		}
	}
	if len(runs.runs) != 1 || runs.runs[0].Prompt != PromptStyle {
		t.Errorf("runs %+v", runs.runs)
	}
}

func TestChangeStyle_genre(t *testing.T) {
	for name, tc := range map[string]struct {
		had, answered string
		sheet         *store.Sheet
		want          string
	}{
		"changed":               {"Folk", "Punk Rock", nil, "Punk Rock"},
		"left out":              {"Folk", "", nil, "Folk"},
		"none, echoed":          {"", "(none)", nil, ""},
		"left out, a reference": {"Folk", "", &store.Sheet{ID: "sh", Traits: goodTraits}, ""},
	} {
		s, _, _ := newStudio(answer(t, map[string]any{"summary": "slow", "caption": goodCaption, "genre": tc.answered}))
		out, err := s.ChangeStyle(t.Context(), StyleRequest{Style: store.Style{Caption: goodCaption, Genre: tc.had}, Instruction: "slower",
			Lyrics: goodLyrics, Sheet: tc.sheet})
		if err != nil {
			t.Fatal(err)
		}
		if out.Genre != tc.want {
			t.Errorf("%s: genre %q, want %q", name, out.Genre, tc.want)
		}
	}
}

func TestSuggestNames(t *testing.T) {
	s, llm, runs := newStudio(
		answer(t, map[string]any{"names": []string{"Linie 31", "linie-31"}}),
		answer(t, map[string]any{"names": []string{"Haltestelle", "«Nachtbus»", "Linie 31", "Vier", "Fünf"}}),
	)
	names, err := s.SuggestNames(t.Context(), NamesRequest{
		SongID: "song1", What: NameTitle, Lyrics: goodLyrics, Language: "de",
		Style: store.Style{Caption: goodCaption}, Instruction: "kürzer", Taken: []string{"Linie 31"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(names, "|"); got != "Haltestelle|Nachtbus|Vier" {
		t.Errorf("names %q", got)
	}
	if llm.calls() != 2 {
		t.Errorf("calls %d, want 2: a list of taken names only is sent back", llm.calls())
	}
	user := llm.lastUser(0)
	for _, w := range []string{"- Linie 31", "What to name: title", "Instruction: kürzer", "Language of the lyrics: de"} {
		if !strings.Contains(user, w) {
			t.Errorf("request lacks %q:\n%s", w, user)
		}
	}
	if len(runs.runs) != 2 || runs.runs[0].Prompt != PromptNames {
		t.Errorf("runs %+v", runs.runs)
	}

	s, llm, _ = newStudio()
	if _, err := s.SuggestNames(t.Context(), NamesRequest{What: "genre"}); err == nil {
		t.Error("an unknown kind was accepted")
	}
	if llm.calls() != 0 {
		t.Errorf("calls %d, want 0", llm.calls())
	}
}

// The requests must be ones the model registry lets through for the conversation model's family; a refusal would
// otherwise only show against the real endpoint.
func TestRequestsPassTheRegistry(t *testing.T) {
	llm := &fakeLLM{answers: []string{draftAnswer(t, nil)}}
	s := New(llm, "glm-5.3-flash", &fakeRuns{}, nil)
	if _, err := s.Draft(t.Context(), DraftRequest{Idea: "x"}); err != nil {
		t.Fatal(err)
	}
	if _, err := llmwire.New(llmwire.Config{}).Validate(llm.reqs[0]); err != nil {
		t.Errorf("the registry refuses the request: %v", err)
	}
}
