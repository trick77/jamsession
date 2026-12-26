package worker

import (
	"encoding/json"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/trick77/jamsession/backend/internal/workerapi"
)

// A score is ABC notation as the music service's transcriber writes it: header fields up to K:, then lines of music,
// each belonging to the voice the last V: named. The worker reads no more of it than it has to.
var (
	// What stands in a line of music. Quoted chord names, decorations, inline fields and tuplets come first, so that
	// their letters are not read as notes. Groups: 1 quote, 2 inline field, 3 its value, 4 accidental, 5 note, 6 its
	// octave marks.
	scoreToken = regexp.MustCompile(`("[^"]*")|![^!]*!|\+[^+]*\+|\[([A-Za-z]):([^\]]*)\]|\(\d+(?::\d*)*|(\^\^|__|\^|_|=)?([A-Ga-g])([,']*)`)
	scoreField = regexp.MustCompile(`^([A-Za-z]):`)
	scoreVoice = regexp.MustCompile(`^\s*V:\s*(\S+)(.*)$`)
	// chordName tells "F#m7" from other quoted text.
	chordName = regexp.MustCompile(`^"[A-G]`)

	scoreKey   = regexp.MustCompile(`(?m)^K:\s*([A-G])([#b]?)\s*(m|min|minor|maj|major)?\s*$`)
	scoreMetre = regexp.MustCompile(`(?m)^M:\s*(\d+)/\d+\s*$`)
	scoreTempo = regexp.MustCompile(`(?m)^Q:\s*(?:(\d+)/(\d+)\s*=\s*)?(\d+(?:\.\d+)?)\s*$`)
)

// readScore is the Tune of a score, its length aside: tempo in quarter notes, key and metre as the service reads them
// from the same headers. A header it has no spelling for stays zero.
func readScore(abc string) workerapi.Tune {
	out := workerapi.Tune{Score: abc}
	if m := scoreKey.FindStringSubmatch(abc); m != nil {
		mode := " major"
		if m[3] == "m" || strings.HasPrefix(m[3], "min") {
			mode = " minor"
		}
		out.Keyscale = m[1] + strings.Replace(m[2], "b", "♭", 1) + mode
	}
	if m := scoreMetre.FindStringSubmatch(abc); m != nil {
		out.Beats, _ = strconv.Atoi(m[1])
	}
	if m := scoreTempo.FindStringSubmatch(abc); m != nil {
		bpm := number(m[3])
		if unit := number(m[2]); unit > 0 {
			bpm *= 4 * number(m[1]) / unit
		}
		out.BPM = int(math.Round(bpm))
	}
	return out
}

// hasNotes says whether anything in the score sounds: speech and noise are written down as rests.
func hasNotes(abc string) bool {
	found := false
	mapScore(abc, func(m []string, _ string) string {
		found = found || m[5] != ""
		return m[0]
	})
	return found
}

// toFollow is the score as the takes get it: without its chord names, so that the model chooses the chords, and with
// the vocal line moved by octaves. Both are done here because the models differ in them: YuE2 drops the service's own
// option for the octaves without a word, and Flash plays the chords it finds.
func toFollow(abc string, octaves int) string {
	vocal, voiced := vocalVoice(abc)
	return mapScore(abc, func(m []string, voice string) string {
		switch {
		case chordName.MatchString(m[1]):
			return ""
		case m[5] == "" || octaves == 0 || voiced && voice != vocal:
			return m[0]
		}
		height := strings.Count(m[6], "'") - strings.Count(m[6], ",") + octaves
		if m[5] >= "a" {
			height++
		}
		// Uppercase is the middle octave, lowercase the one above.
		if height >= 1 {
			return m[4] + strings.ToLower(m[5]) + strings.Repeat("'", height-1)
		}
		return m[4] + strings.ToUpper(m[5]) + strings.Repeat(",", -height)
	})
}

// scoreBytes is the most room the score takes in a request: as the app sends it, or as the service gets it. A
// note has a mark for each octave away from the middle, so a score is longest moved as far as it goes.
func scoreBytes(abc string) int {
	most := 0
	for _, s := range []string{abc, toFollow(abc, workerapi.MaxOctaves), toFollow(abc, -workerapi.MaxOctaves)} {
		raw, _ := json.Marshal(s) // a string always encodes
		most = max(most, len(raw))
	}
	return most
}

// voice is a V: field: a name and what else it says ("clef=treble name=…").
type voice struct{ name, rest string }

// inlineVoice reads a token's [V:…]; ok is false for every other token.
func inlineVoice(m []string) (v voice, ok bool) {
	if m[2] != "V" {
		return voice{}, false
	}
	name, rest, _ := strings.Cut(strings.TrimSpace(m[3]), " ")
	return voice{name, rest}, name != ""
}

// voices lists the score's V: fields in order, a voice once per field that names it.
func voices(abc string) []voice {
	var out []voice
	body := false
	for line := range strings.SplitSeq(abc, "\n") {
		if m := scoreVoice.FindStringSubmatch(line); m != nil {
			rest, _, _ := strings.Cut(m[2], "%")
			out = append(out, voice{m[1], rest})
			continue
		}
		if m := scoreField.FindStringSubmatch(line); m != nil {
			body = body || m[1] == "K"
			continue
		}
		if !body {
			continue
		}
		music, _, _ := strings.Cut(line, "%")
		for _, m := range scoreToken.FindAllStringSubmatch(music, -1) {
			if v, ok := inlineVoice(m); ok {
				out = append(out, v)
			}
		}
	}
	return out
}

// vocalVoice is the voice that holds the sung melody: one named like a vocal, else the first. voiced is false for a
// score without voices, one line and all of it sung.
func vocalVoice(abc string) (name string, voiced bool) {
	all := voices(abc)
	if len(all) == 0 {
		return "", false
	}
	for _, v := range all {
		if text := strings.ToLower(v.name + " " + v.rest); strings.Contains(text, "vocal") || strings.Contains(text, "voice") {
			return v.name, true
		}
	}
	return all[0].name, true
}

// mapScore replaces every token in the score's lines of music with what fn makes of it. fn gets scoreToken's groups
// and the voice the token belongs to. Headers and comments stay as they are.
func mapScore(abc string, fn func(m []string, voice string) string) string {
	lines := strings.Split(abc, "\n")
	current, body := "", false
	for i, line := range lines {
		if m := scoreVoice.FindStringSubmatch(line); m != nil {
			current = m[1]
			continue
		}
		if m := scoreField.FindStringSubmatch(line); m != nil {
			if m[1] == "K" && !body {
				// Music before the first V: line of the body belongs to the first voice.
				body, current = true, ""
				if all := voices(abc); len(all) > 0 {
					current = all[0].name
				}
			}
			continue
		}
		if !body {
			continue
		}
		music, comment, commented := strings.Cut(line, "%")
		music = scoreToken.ReplaceAllStringFunc(music, func(token string) string {
			m := scoreToken.FindStringSubmatch(token)
			if v, ok := inlineVoice(m); ok {
				current = v.name
			}
			return fn(m, current)
		})
		if commented {
			music += "%" + comment
		}
		lines[i] = music
	}
	return strings.Join(lines, "\n")
}
