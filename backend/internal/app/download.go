package app

import (
	"cmp"
	"encoding/json"
	"math"
	"slices"
	"strings"
	"unicode"

	"github.com/trick77/jamsession/backend/internal/store"
	"github.com/trick77/jamsession/backend/internal/tags"
	"github.com/trick77/jamsession/backend/internal/workerapi"
)

// fallbackName names a download of a song that has neither a title nor an artist yet.
const fallbackName = "jamsession"

// maxName bounds a file name's stem in runes: well inside what any file system takes, with room for " (1)".
const maxName = 120

// plainLyrics is the lyrics as a player shows them: without the section tags ("[verse]") that are there for the
// music model, and with at most one empty line between sections.
func plainLyrics(body string) string {
	var out []string
	for line := range strings.SplitSeq(strings.ReplaceAll(body, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			continue
		}
		if line == "" && (len(out) == 0 || out[len(out)-1] == "") {
			continue
		}
		out = append(out, line)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

// timedLyrics is what the listening heard of a take as a player scrolls it: one fragment per line that is sung, at
// the moment it starts. Lines the take does not sing have no time and are left out; the plain lyrics keep them.
// nil when no line has a time.
func timedLyrics(lines []store.Line) []tags.Synced {
	sung := make([]store.Line, 0, len(lines))
	for _, l := range lines {
		if (l.State == store.LineSure || l.State == store.LineUnsure) && strings.TrimSpace(l.Text) != "" {
			sung = append(sung, l)
		}
	}
	// The lines come in the order of the text; a take may sing them in another. Stable: lines sharing a start
	// keep the text's order.
	slices.SortStableFunc(sung, func(a, b store.Line) int { return cmp.Compare(a.Start, b.Start) })
	var out []tags.Synced
	for _, l := range sung {
		text := strings.TrimSpace(l.Text)
		// A backing line reads as one in a player too.
		if l.Backing && !strings.HasPrefix(text, "(") {
			text = "(" + text + ")"
		}
		if len(out) > 0 {
			text = "\n" + text
		}
		ms := math.Round(max(l.Start, 0) * 1000)
		out = append(out, tags.Synced{Text: text, Millis: uint32(min(ms, math.MaxUint32))})
	}
	return out
}

// genreOf is the genre of a style. One from before genres were kept has it at the start of its caption, where the
// writing rules put it; only something as short as a genre's name is taken from there.
func genreOf(st store.Style) string {
	if st.Genre != "" {
		return st.Genre
	}
	first, _, _ := strings.Cut(st.Caption, ",")
	words := strings.Fields(first)
	if len(words) == 0 || len(words) > 3 || strings.ContainsAny(first, ".;:") {
		return ""
	}
	for i, w := range words {
		r := []rune(w)
		r[0] = unicode.ToUpper(r[0])
		words[i] = string(r)
	}
	return strings.Join(words, " ")
}

// tempoAndKey is what the music model planned for the take, else what the style asked for; 0 and "" where neither
// says.
func tempoAndKey(plan string, st store.Style) (bpm int, key string) {
	var p workerapi.Plan
	// A take without a plan, or with one that cannot be read, still has its style.
	if json.Unmarshal([]byte(plan), &p) != nil {
		p = workerapi.Plan{}
	}
	return cmp.Or(p.BPM, st.BPM), cmp.Or(tagKey(p.Keyscale), tagKey(st.Keyscale))
}

// tagKey is a key ("F# minor", "B♭ major") as an ID3 tag spells it ("F#m", "Bb"); empty for one it cannot read.
func tagKey(keyscale string) string {
	note, mode, ok := strings.Cut(strings.TrimSpace(keyscale), " ")
	note = strings.NewReplacer("♭", "b", "♯", "#").Replace(note)
	if !ok || note == "" || len(note) > 2 || note[0] < 'A' || note[0] > 'G' || (len(note) == 2 && note[1] != 'b' && note[1] != '#') {
		return ""
	}
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "major":
		return note
	case "minor":
		return note + "m"
	}
	return ""
}

// iso3 maps the two-letter codes lyrics carry to the three-letter ones an ID3 tag wants.
var iso3 = map[string]string{
	"ar": "ara", "cs": "ces", "da": "dan", "de": "deu", "el": "ell", "en": "eng", "es": "spa", "fi": "fin",
	"fr": "fra", "he": "heb", "hi": "hin", "hu": "hun", "id": "ind", "it": "ita", "ja": "jpn", "ko": "kor",
	"la": "lat", "nl": "nld", "no": "nor", "pl": "pol", "pt": "por", "ro": "ron", "ru": "rus", "sv": "swe",
	"tr": "tur", "uk": "ukr", "vi": "vie", "zh": "zho",
}

// language3 is the tag's language for a lyrics language ("de", "de-CH", "deu"); empty for one it does not know,
// which the tag writes as undetermined.
func language3(code string) string {
	code = strings.ToLower(strings.TrimSpace(code))
	if i := strings.IndexAny(code, "-_"); i >= 0 {
		code = code[:i]
	}
	if len(code) == 3 && strings.IndexFunc(code, func(r rune) bool { return r < 'a' || r > 'z' }) < 0 {
		return code
	}
	return iso3[code]
}

// clean makes s fit for a file name on any system: no path separators, none of the characters Windows refuses,
// no control characters, no dots or spaces at the ends.
func clean(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsControl(r):
			return -1
		case strings.ContainsRune(`/\:*?"<>|`, r):
			return ' '
		}
		return r
	}, s)
	return strings.Trim(strings.Join(strings.Fields(s), " "), ". ")
}

// fileName is "Artist - Title.mp3", or what there is of it.
func fileName(artist, title string) string {
	artist, title = clean(artist), clean(title)
	name := fallbackName
	switch {
	case artist != "" && title != "":
		name = artist + " - " + title
	case title != "":
		name = title
	case artist != "":
		name = artist
	}
	if r := []rune(name); len(r) > maxName {
		name = strings.TrimRight(string(r[:maxName]), ". ")
	}
	return name + ".mp3"
}

// attachment is the Content-Disposition for a download of that name: a plain ASCII filename for clients that know
// nothing else, and the real one as filename* (RFC 6266), which every current browser prefers.
func attachment(name string) string {
	var ascii, utf8 strings.Builder
	for _, r := range name {
		if r < 0x20 || r > 0x7e || r == '"' || r == '\\' {
			ascii.WriteByte('_')
		} else {
			ascii.WriteRune(r)
		}
	}
	const hex = "0123456789ABCDEF"
	for _, b := range []byte(name) {
		switch {
		case b >= 'a' && b <= 'z', b >= 'A' && b <= 'Z', b >= '0' && b <= '9', strings.IndexByte("-._~", b) >= 0:
			// The rest of RFC 5987's attr-char is left encoded too: harmless, and one list less to get wrong.
			utf8.WriteByte(b)
		default:
			utf8.WriteByte('%')
			utf8.WriteByte(hex[b>>4])
			utf8.WriteByte(hex[b&0xf])
		}
	}
	return `attachment; filename="` + ascii.String() + `"; filename*=UTF-8''` + utf8.String()
}
