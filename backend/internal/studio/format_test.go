package studio

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestFormatLyrics(t *testing.T) {
	for name, tc := range map[string]struct{ in, want string }{
		"blank line before each tag, none doubled": {
			"[Intro]\n[Verse 1]\na\nb\n[Chorus]\n\n\nc\r\n\r\n[Outro]",
			"[Intro]\n\n[Verse 1]\na\nb\n\n[Chorus]\nc\n\n[Outro]",
		},
		"lines trimmed, inner space collapsed": {
			"  [Verse 1]  \n   a    b  \n",
			"[Verse 1]\na b",
		},
		"numbering, emoji": {
			"[Verse 1]\n1. eins\n2) zwei 🎵\n3. drei\nvier ✨",
			"[Verse 1]\neins\nzwei\ndrei\nvier",
		},
		"numbering that starts over with each section": {
			"**Verse 1**\n1. eins\n2. zwei\n[Chorus] 1. drei\n2. vier",
			"[Verse 1]\neins\nzwei\n\n[Chorus]\ndrei\nvier",
		},
		"bullets": {
			"[Verse 1]\n- eins\n- zwei\n- drei\nvier",
			"[Verse 1]\neins\nzwei\ndrei\nvier",
		},
		"dots as bullets, a dash of speech among them": {
			"[Verse 1]\n• eins\n• – Wer bist du?\n• drei",
			"[Verse 1]\neins\n– Wer bist du?\ndrei",
		},
		"a line that begins with an ordinal stays whole": {
			"[Verse 1]\n24. Dezember, der Bahnhof leer\nDer Zug kommt nicht\n1. Klasse fährt ohne mich",
			"[Verse 1]\n24. Dezember, der Bahnhof leer\nDer Zug kommt nicht\n1. Klasse fährt ohne mich",
		},
		"ordinals that do not count up are no list": {
			"[Verse 1]\n24. Dezember, der Bahnhof leer\n25. Dezember, ich bin noch hier\nDer Zug kommt nicht",
			"[Verse 1]\n24. Dezember, der Bahnhof leer\n25. Dezember, ich bin noch hier\nDer Zug kommt nicht",
		},
		"a line that begins with a dash of speech stays whole": {
			"[Verse 1]\n– Wer bist du?, fragt sie\nIch sage nichts\n- und geh\nDie Tür fällt zu",
			"[Verse 1]\n– Wer bist du?, fragt sie\nIch sage nichts\n- und geh\nDie Tür fällt zu",
		},
		"one marked line of one is no list": {"- nur ich", "- nur ich"},
		"headings become tags": {
			"## Verse 1\na\nChorus:\nb\n**Bridge**\nc\nPre-Chorus:\nd",
			"[Verse 1]\na\n\n[Chorus]\nb\n\n[Bridge]\nc\n\n[Pre-Chorus]\nd",
		},
		"a line that only ends on a colon stays a line": {
			"[Verse 1]\nSie sagte:\nkomm",
			"[Verse 1]\nSie sagte:\nkomm",
		},
		"tag with words behind it": {
			"[Verse 1] erste Zeile\n[Chorus][Whispered] zweite",
			"[Verse 1]\nerste Zeile\n\n[Chorus]\n\n[Whispered]\nzweite",
		},
		"arrangement note dashes": {
			"[Chorus – Full Band,  Stacked Harmonies]\na\n[Pre-Chorus: Snare Build]\nb\n[Verse 2 -Piano]\nc\n[Guitar Solo - ]",
			"[Chorus - Full Band, Stacked Harmonies]\na\n\n[Pre-Chorus - Snare Build]\nb\n\n[Verse 2 - Piano]\nc\n\n[Guitar Solo]",
		},
		"stage directions and fences go": {
			"```\n[Verse 1]\n*soft guitar*\na\n```",
			"[Verse 1]\na",
		},
		"ad-libs stay": {
			"[Chorus]\nKomm heim (oh yeah)\n(Aaaah)",
			"[Chorus]\nKomm heim (oh yeah)\n(Aaaah)",
		},
		"swiss spelling": {"[Verse 1]\nDie Straße heißt", "[Verse 1]\nDie Strasse heisst"},
	} {
		if got := formatLyrics(tc.in, nil); got != tc.want {
			t.Errorf("%s:\n%q\nwant\n%q", name, got, tc.want)
		}
	}
}

func TestCleanTag_dropsNegativesAndAvoided(t *testing.T) {
	avoid := []string{"Autotune", "trap hi-hats"}
	for in, want := range map[string]string{
		"[Chorus - No Drums, Full Band]":                  "[Chorus - Full Band]",
		"[Verse 1 - Auto-Tune Vocal, Piano]":              "[Verse 1 - Piano]",
		"[Bridge - Without Trap Hi Hats]":                 "[Bridge]",
		"[Outro - Drum-Free, Piano Fades Out]":            "[Outro - Piano Fades Out]",
		"[Verse 2 - Kein Schlagzeug, Gitarre]":            "[Verse 2 - Gitarre]",
		"[Chorus - Nothing But Piano, Knotted Harmonies]": "[Chorus - Nothing But Piano, Knotted Harmonies]",
	} {
		if got := cleanTag(in, avoid); got != want {
			t.Errorf("cleanTag(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSungLines(t *testing.T) {
	got := SungLines("[Verse 1 - Piano]\n a \n\nb\n[Solo]\n\n[Chorus]\nc")
	if !slices.Equal(got, []string{"a", "b", "c"}) {
		t.Errorf("SungLines = %q", got)
	}
	if IsTag("[]") || IsTag("[a] b") || IsTag("[a][b]") || !IsTag(" [Verse 1] ") {
		t.Error("IsTag")
	}
}

func TestCleanCaption(t *testing.T) {
	for _, tc := range []struct {
		in, want string
		bpm      int
	}{
		{"Synthwave, female vocal", "Synthwave, female vocal", 0},
		{`"Synthwave,  female vocal"` + "\n", "Synthwave, female vocal", 0},
		{"Synthwave, 96 BPM, female vocal, in the key of F# minor, 4/4 time, wide mix", "Synthwave, female vocal, wide mix", 96},
		{"Slow waltz at 90bpm in 3/4. Female vocal in A minor. Warm mix.", "Slow waltz. Female vocal. Warm mix.", 90},
		{"[Verse] Lo-fi hip hop, mellow keys 🎹", "Lo-fi hip hop, mellow keys", 0},
		{"A major-label sheen, a minor detail", "A major-label sheen, a minor detail", 0},
		{"Bossa nova, D major, nylon guitar", "Bossa nova, nylon guitar", 0},
		{"Classic barroom country: bright lead. Fiddle answers the vocal lines.", "Classic barroom country: bright lead. Fiddle answers the vocal lines.", 0},
	} {
		got, bpm := cleanCaption(tc.in)
		if got != tc.want || bpm != tc.bpm {
			t.Errorf("cleanCaption(%q) = %q, %d; want %q, %d", tc.in, got, bpm, tc.want, tc.bpm)
		}
	}
}

func TestUnwanted(t *testing.T) {
	avoid := []string{"autotune", "trap hi-hats", "ab", "rap", "Saxofon"}
	for phrase, want := range map[string]bool{
		// A short name matches as a whole word only, plural included.
		"rap vocals":                true,
		"melodic raps":              true,
		"trap-style hi-hats":        false,
		"extra punchy drums":        false,
		"rapid strumming":           false,
		"rapped verse":              false,
		"wrap-around pads":          false,
		"contra punk":               false,
		"autotuned lead vocal":      true,
		"a trap hi-hat pattern":     true,
		"Trap-Hi-Hats":              true,
		"langes Saxofonsolo":        true,
		"two saxofones":             true,
		"semiautotune":              false,
		"trap beat, hi and loud":    false,
		"hi hats over a trap kit":   false,
		"no autotune":               true,
		"without drums":             true,
		"drum-free mix":             true,
		"vocals that aren't tuned":  true,
		"non-electronic":            true,
		"ohne Schlagzeug":           true,
		"kein Bass":                 true,
		"Auto-Tune lead":            true,
		"rolling trap hi hats":      true,
		"natural dry vocal":         false,
		"acoustic drum kit":         false,
		"bossa nova":                false,
		"knotted harmonies":         false,
		"a cappella intro":          false,
		"notes ring out":            false,
		"carefree and bright":       false,
		"relentless driving rhythm": false,
		"slab of bass":              false, // "ab" is too short to count as a name
	} {
		if got := unwanted(phrase, avoid); got != want {
			t.Errorf("unwanted(%q) = %v, want %v", phrase, got, want)
		}
	}
}

func TestAvoidTerms(t *testing.T) {
	got := avoidTerms(
		[]string{"kein Autotune", "Keine Trap-Hi-Hats", "ohne Saxofon", "no banjo", "bitte nicht so laut", "Dudelsack"},
		[]string{"autotune", "one two three four five"},
	)
	want := []string{"Autotune", "Trap-Hi-Hats", "Saxofon", "banjo", "so laut", "autotune"}
	if !slices.Equal(got, want) {
		t.Errorf("avoidTerms = %q, want %q", got, want)
	}
}

func TestDropUnwanted(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"no drums, soft piano, warm", "soft piano, warm"},
		{"Soft piano. No drums. warm mix.", "Soft piano. Warm mix."},
		{"Soft piano, no drums. Warm mix", "Soft piano. Warm mix"},
		{"soft piano; no drums; warm", "soft piano; warm"},
		{"no drums", ""},
	} {
		if got := dropUnwanted(tc.in, nil); got != tc.want {
			t.Errorf("dropUnwanted(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestCleanValues(t *testing.T) {
	for in, want := range map[string]string{
		"A minor": "A minor", "a  MINOR": "A minor", "Bb major": "B♭ major", "B♭ Major": "B♭ major",
		"F# minor": "F# minor", "f♯ min": "F# minor", "E flat major": "E♭ major", "C-sharp minor": "C# minor",
		"Am": "A minor", "C maj": "C major", "B minor": "B minor", "G-major": "G major",
		"a-Moll": "", "H minor": "", "": "", "minor": "", "A": "",
	} {
		if got := cleanKeyscale(in); got != want {
			t.Errorf("cleanKeyscale(%q) = %q, want %q", in, got, want)
		}
	}
	if cleanBPM(39) != 0 || cleanBPM(40) != 40 || cleanBPM(220) != 220 || cleanBPM(221) != 0 {
		t.Error("cleanBPM")
	}
	if cleanBeats(3) != 3 || cleanBeats(4) != 4 || cleanBeats(6) != 6 || cleanBeats(5) != 0 || cleanBeats(0) != 0 {
		t.Error("cleanBeats")
	}
	if cleanSeconds(0) != 0 || cleanSeconds(-5) != 0 || cleanSeconds(10) != 30 || cleanSeconds(180) != 180 || cleanSeconds(9000) != 600 {
		t.Error("cleanSeconds")
	}
	for in, want := range map[string]string{"de": "de", " DE ": "de", "pt-BR": "pt", "zh_CN": "zh", "German": "", "": "", "d": ""} {
		if got := cleanLanguage(in); got != want {
			t.Errorf("cleanLanguage(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCleanNames(t *testing.T) {
	got := cleanNames([]string{" A  B ", "a b", `"C"`, "", "✨", "Taken!", "D", "E"}, []string{"taken"}, 3)
	if !slices.Equal(got, []string{"A B", "C", "D"}) {
		t.Errorf("cleanNames = %q", got)
	}
}

func TestLenientJSON(t *testing.T) {
	var v struct {
		A, B, C, D, E number
		T, U          text
	}
	raw := `noise {"a": 96, "b": "120 BPM", "c": 95.6, "d": null, "e": "fast", "t": ["x", "y"], "u": "z"} noise`
	if err := decode(raw, &v); err != nil {
		t.Fatal(err)
	}
	if v.A != 96 || v.B != 120 || v.C != 96 || v.D != 0 || v.E != 0 || v.T != "x\ny" || v.U != "z" {
		t.Errorf("decoded %+v", v)
	}
	if err := decode(`{"t": 5}`, &v); err == nil {
		t.Error("a number was read as text")
	}
	if err := decode("no object", &v); err == nil || !strings.Contains(err.Error(), "no JSON object") {
		t.Errorf("err %v", err)
	}
	var n number
	if err := json.Unmarshal([]byte(`{"x":1}`), &n); err != nil || n != 0 {
		t.Errorf("an object as a number: %v, %d", err, n)
	}
}
