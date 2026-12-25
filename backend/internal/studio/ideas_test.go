package studio

import (
	"strings"
	"testing"
	"time"
)

func TestIdeas(t *testing.T) {
	s, llm, runs := newStudio(
		// "for" was suggested before: the set is sent back.
		answer(t, map[string]any{"story": "Der Hauswart räumt den Estrich", "for": "für luca, der morgen auszieht!", "wink": "Die Waschküche am Dienstag"}),
		answer(t, map[string]any{"story": " «Der Hauswart räumt den Estrich.» ", "for": "Für Mara zum ersten Schultag 🎒", "wink": "Die Strasse heißt wie ich"}),
	)
	ideas, err := s.Ideas(t.Context(), IdeasRequest{
		Recent: []string{"Für Luca, der morgen auszieht"},
		Titles: []string{"Nachtzug nach Chur"},
		Day:    time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	want := "Der Hauswart räumt den Estrich|Für Mara zum ersten Schultag|Die Strasse heisst wie ich"
	if got := strings.Join(ideas, "|"); got != want {
		t.Errorf("ideas %q, want %q", got, want)
	}
	if llm.calls() != 2 {
		t.Errorf("calls %d, want 2", llm.calls())
	}
	user := llm.lastUser(0)
	for _, w := range []string{"Date: Friday, 25 December 2026", "- Für Luca, der morgen auszieht", "- Nachtzug nach Chur"} {
		if !strings.Contains(user, w) {
			t.Errorf("request lacks %q:\n%s", w, user)
		}
	}
	// No song: the calls are recorded under none.
	if len(runs.runs) != 2 || runs.runs[0].Prompt != PromptIdeas || runs.runs[0].SongID != "" {
		t.Errorf("runs %+v", runs.runs)
	}
}

func TestIdeasRefused(t *testing.T) {
	long := strings.Repeat("sehr ", 20) + "lang"
	for name, a := range map[string]map[string]any{
		"one missing": {"story": "Der Hauswart räumt den Estrich", "for": "", "wink": "Die Waschküche am Dienstag"},
		"two alike":   {"story": "Die Waschküche am Dienstag", "for": "Für Mara", "wink": "die waschküche am dienstag"},
		"too long":    {"story": long, "for": "Für Mara", "wink": "Die Waschküche am Dienstag"},
	} {
		s, llm, _ := newStudio(answer(t, a), answer(t, a))
		if ideas, err := s.Ideas(t.Context(), IdeasRequest{}); err == nil {
			t.Errorf("%s: accepted as %q", name, ideas)
		}
		if llm.calls() != 2 {
			t.Errorf("%s: calls %d, want 2", name, llm.calls())
		}
	}
}
