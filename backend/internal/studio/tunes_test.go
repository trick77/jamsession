package studio

import (
	"strings"
	"testing"
)

func TestTuneReachesTheWriter(t *testing.T) {
	for name, user := range map[string]func(*Tune) string{
		"draft":  func(tune *Tune) string { return draftUser(DraftRequest{Idea: "rain", Tune: tune}) },
		"lyrics": func(tune *Tune) string { return lyricsUser(LyricsRequest{Lyrics: "[verse]\nla", Tune: tune}) },
		"style":  func(tune *Tune) string { return styleUser(StyleRequest{Instruction: "warmer", Tune: tune}) },
	} {
		if got := user(nil); strings.Contains(got, "Tune:") {
			t.Errorf("%s without a tune speaks of one:\n%s", name, got)
		}
		if got := user(&Tune{}); !strings.Contains(got, "Tune: given, its length is not known yet\n") {
			t.Errorf("%s with a tune not listened to yet:\n%s", name, got)
		}
		if got := user(&Tune{Seconds: 201.7}); !strings.Contains(got, "Tune: given, 3:21 long\n") {
			t.Errorf("%s with a tune:\n%s", name, got)
		}
	}
}
