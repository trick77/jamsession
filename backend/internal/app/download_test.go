package app

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestPlainLyrics(t *testing.T) {
	for in, want := range map[string]string{
		"":                               "",
		"[verse]\nla la\n[chorus]\nhey":  "la la\nhey",
		"[intro]\n\n[verse 1]\r\na\r\nb": "a\nb",
		"a\n\n\n\n[bridge]\n\n\nb\n\n":   "a\n\nb",
		"  [Verse]  \n  padded  ":        "padded",
		"keeps [inline] words":           "keeps [inline] words",
		"[instrumental]":                 "",
	} {
		if got := plainLyrics(in); got != want {
			t.Errorf("plainLyrics(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLanguage3(t *testing.T) {
	for in, want := range map[string]string{
		"de": "deu", "DE": "deu", "de-CH": "deu", "en_US": "eng", "fr": "fra", "deu": "deu", " it ": "ita",
		"": "", "xx": "", "german": "", "d3u": "",
	} {
		if got := language3(in); got != want {
			t.Errorf("language3(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestFileName(t *testing.T) {
	for _, tc := range []struct{ artist, title, want string }{
		{"Die Weichen", "Nachtzug", "Die Weichen - Nachtzug.mp3"},
		{"", "Nachtzug", "Nachtzug.mp3"},
		{"Die Weichen", "", "Die Weichen.mp3"},
		{"", "", "jamsession.mp3"},
		{"AC/DC", `What? "Now": <yes>|no*`, "AC DC - What Now yes no.mp3"},
		{"..", "  .hidden.  ", "hidden.mp3"},
		{"a\x00b\n", "c\td", "ab - cd.mp3"},
		{`\\server\share`, "..", "server share.mp3"},
	} {
		if got := fileName(tc.artist, tc.title); got != tc.want {
			t.Errorf("fileName(%q, %q) = %q, want %q", tc.artist, tc.title, got, tc.want)
		}
	}
	long := fileName(strings.Repeat("ü", 200), "t")
	if n := utf8.RuneCountInString(long); n != maxName+len(".mp3") || !utf8.ValidString(long) {
		t.Errorf("long name: %d runes, valid %v", n, utf8.ValidString(long))
	}
}

func TestAttachment(t *testing.T) {
	for name, want := range map[string]string{
		"plain.mp3":        `attachment; filename="plain.mp3"; filename*=UTF-8''plain.mp3`,
		"Für Elise.mp3":    `attachment; filename="F_r Elise.mp3"; filename*=UTF-8''F%C3%BCr%20Elise.mp3`,
		"100% (live).mp3":  `attachment; filename="100% (live).mp3"; filename*=UTF-8''100%25%20%28live%29.mp3`,
		"a;b,c'd.mp3":      `attachment; filename="a;b,c'd.mp3"; filename*=UTF-8''a%3Bb%2Cc%27d.mp3`,
		"夜行列車.mp3":         `attachment; filename="____.mp3"; filename*=UTF-8''%E5%A4%9C%E8%A1%8C%E5%88%97%E8%BB%8A.mp3`,
		"quo\"te\\back.x":  `attachment; filename="quo_te_back.x"; filename*=UTF-8''quo%22te%5Cback.x`,
		"line\r\nbreak.x":  `attachment; filename="line__break.x"; filename*=UTF-8''line%0D%0Abreak.x`,
		"tilde~under_.mp3": `attachment; filename="tilde~under_.mp3"; filename*=UTF-8''tilde~under_.mp3`,
	} {
		if got := attachment(name); got != want {
			t.Errorf("attachment(%q)\n got %s\nwant %s", name, got, want)
		}
	}
}
