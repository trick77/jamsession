package studio

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/trick77/jamsession/backend/internal/workerapi"
)

// What a model answers has no guaranteed shape, whatever the prompt says. Everything here turns an answer into
// something the music model reads the way it was meant, or says why it cannot.

// Limit is the most characters the music model takes: the caption and the lyrics together.
const Limit = workerapi.MaxText

const (
	// captionMax keeps a caption from eating the room the lyrics need; the model's own examples end near 600.
	captionMax = 600
	// captionFloor is the least a caption needs to still name genre, voice, instruments and mood. A caption is
	// never shortened below it: lyrics that leave less room are too long.
	captionFloor = 160
)

// ErrLyricsTooLong says the lyrics leave no room for a caption within Limit. Lyrics are never cut to fit.
var ErrLyricsTooLong = errors.New("studio: the lyrics are too long for one recording")

// Recordable reports whether lyrics leave room for a caption beside them, so that they can be recorded at all.
func Recordable(lyrics string) bool {
	return utf8.RuneCountInString(lyrics) <= Limit-captionFloor
}

// Fit returns the caption as it may be sent with these lyrics: unchanged when both fit into Limit, else shortened
// by whole phrases from its end. It fails with ErrLyricsTooLong when the lyrics leave too little room.
func Fit(caption, lyrics string) (string, error) {
	caption = strings.TrimSpace(caption)
	have := utf8.RuneCountInString(caption)
	room := min(Limit-utf8.RuneCountInString(lyrics), captionMax)
	if have <= room {
		return caption, nil
	}
	if room < min(have, captionFloor) {
		return "", ErrLyricsTooLong
	}
	return shorten(caption, room), nil
}

// phraseEnd separates the phrases of a caption. A full stop counts only before a space: "close-mic'd vs. room"
// is rare, "2.5" must not split.
var phraseEnd = regexp.MustCompile(`[,;]\s*|\.\s+`)

// shorten cuts s to at most n characters at the last phrase boundary that fits, else at the last word.
func shorten(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	head := string([]rune(s)[:n+1])
	cut := -1
	for _, loc := range phraseEnd.FindAllStringIndex(head, -1) {
		cut = loc[0]
	}
	if cut <= 0 {
		head = string([]rune(s)[:n])
		if cut = strings.LastIndexByte(head, ' '); cut <= 0 {
			return head
		}
	}
	return strings.TrimRight(head[:cut], " ,;.")
}

// extractJSON returns the outermost {...} of a reply, tolerating prose and code fences around it.
func extractJSON(s string) (string, error) {
	start := strings.IndexByte(s, '{')
	end := strings.LastIndexByte(s, '}')
	if start < 0 || end <= start {
		return "", errors.New("the answer holds no JSON object")
	}
	return s[start : end+1], nil
}

// decode reads the JSON object of a reply into dst.
func decode(raw string, dst any) error {
	obj, err := extractJSON(raw)
	if err != nil {
		return err
	}
	if err := json.Unmarshal([]byte(obj), dst); err != nil {
		return fmt.Errorf("the answer is not valid JSON: %w", err)
	}
	return nil
}

// number is a whole number however the model wrote it: 96, 96.0, "96", "96 BPM", null.
type number int

var digits = regexp.MustCompile(`\d+`)

func (n *number) UnmarshalJSON(b []byte) error {
	*n = 0
	var f float64
	if json.Unmarshal(b, &f) == nil {
		*n = number(f + 0.5)
		return nil
	}
	var s string
	if json.Unmarshal(b, &s) == nil {
		if v, err := strconv.Atoi(digits.FindString(s)); err == nil {
			*n = number(v)
		}
	}
	return nil
}

// angle is a hue however the model wrote it (212, 212.4, "212"), and whether it wrote one at all: unlike a tempo, a
// hue of 0 is a colour, so "none given" cannot be 0.
type angle struct {
	deg float64
	set bool
}

var decimal = regexp.MustCompile(`-?\d+(?:\.\d+)?`)

func (a *angle) UnmarshalJSON(b []byte) error {
	*a = angle{}
	var f *float64
	if json.Unmarshal(b, &f) == nil {
		if f != nil {
			a.deg, a.set = *f, true
		}
		return nil
	}
	var s string
	if json.Unmarshal(b, &s) == nil {
		if v, err := strconv.ParseFloat(decimal.FindString(s), 64); err == nil {
			a.deg, a.set = v, true
		}
	}
	return nil
}

// cleanHue brings an angle onto the colour wheel: 360 is red again, -30 is 330.
func cleanHue(deg float64) int {
	n := int(math.Round(math.Mod(deg, 360)))
	return ((n % 360) + 360) % 360
}

// text is a string that a model may also send as a list of lines.
type text string

func (t *text) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err == nil {
		*t = text(s)
		return nil
	}
	var lines []string
	if err := json.Unmarshal(b, &lines); err != nil {
		return errors.New("expected a string")
	}
	*t = text(strings.Join(lines, "\n"))
	return nil
}

// swiss spells German the Swiss way. The sharp s occurs in no other language written here.
func swiss(s string) string {
	return strings.NewReplacer("ß", "ss", "ẞ", "SS").Replace(s)
}

// isPictograph reports emoji and other symbols nobody sings.
func isPictograph(r rune) bool {
	switch {
	case r >= 0x1F000 && r <= 0x1FAFF, r >= 0x2600 && r <= 0x27BF, r >= 0x2B00 && r <= 0x2BFF:
		return true
	case r == 0xFE0F, r == 0x200D, r == 0x20E3:
		return true
	}
	return false
}

func stripPictographs(s string) string {
	return strings.Map(func(r rune) rune {
		if isPictograph(r) {
			return -1
		}
		return r
	}, s)
}

var spaces = regexp.MustCompile(`\s+`)

// oneLine collapses all whitespace runs into single spaces.
func oneLine(s string) string {
	return strings.TrimSpace(spaces.ReplaceAllString(s, " "))
}

// IsTag reports whether a line is a section tag such as "[Chorus - Full Band]".
func IsTag(line string) bool {
	t := strings.TrimSpace(line)
	return len(t) > 2 && strings.HasPrefix(t, "[") && strings.HasSuffix(t, "]") &&
		!strings.ContainsAny(t[1:len(t)-1], "[]")
}

// SungLines lists the lines of lyrics that are sung, in order: no tags, no blank lines. A line mark counts into
// this list from 1.
func SungLines(lyrics string) []string {
	var out []string
	for line := range strings.SplitSeq(lyrics, "\n") {
		if line = strings.TrimSpace(line); line != "" && !IsTag(line) {
			out = append(out, line)
		}
	}
	return out
}

// The markers a model may put before every line when it writes lyrics as a list. A sung line can begin the same
// way ("24. Dezember", "– Wer bist du?"), so a marker goes only where listMarker finds a list.
var (
	numberMarker  = regexp.MustCompile(`^(\d{1,3})[.)]\s+`)
	bulletMarkers = []*regexp.Regexp{
		regexp.MustCompile(`^-\s+`), regexp.MustCompile(`^•\s+`), regexp.MustCompile(`^–\s+`),
	}
)

var (
	leadingTag  = regexp.MustCompile(`^(\[[^\[\]]+\])\s*(.+)$`)
	sectionName = regexp.MustCompile(`(?i)^(intro|verse|pre-?chorus|chorus|post-?chorus|bridge|breakdown|interlude|hook|refrain|outro|final chorus|instrumental break|instrumental|guitar solo|solo)( \d+)?$`)
	tagDash     = regexp.MustCompile(`\s*(?:[–—:]|\s-\s?|\s?-\s)\s*`)
)

// formatLyrics lays lyrics out the way the music model reads them: every line trimmed, section tags on their own
// lines with one blank line before each, and nothing that is not sung: no numbering, no emoji, no markdown. avoid
// names things that must not be mentioned in a tag's arrangement note.
func formatLyrics(s string, avoid []string) string {
	s = swiss(stripPictographs(strings.ReplaceAll(s, "\r\n", "\n")))
	raws := strings.Split(s, "\n")
	marker := listMarker(raws)
	var lines []string
	for _, raw := range raws {
		lines = append(lines, lyricLines(raw, marker, avoid)...)
	}
	out := make([]string, 0, len(lines)+8)
	for _, line := range lines {
		last := ""
		if len(out) > 0 {
			last = out[len(out)-1]
		}
		switch {
		case line == "":
			// A blank line only ever separates two sung lines; before a tag one is added below.
			if len(out) == 0 || last == "" || IsTag(last) {
				continue
			}
		case IsTag(line):
			if len(out) > 0 && last != "" {
				out = append(out, "")
			}
		}
		out = append(out, line)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

// unmark takes the markdown off one line as the model wrote it. marked says it was set off as a heading; ok is
// false for what is no line at all: a code fence or a stage direction.
func unmark(raw string) (line string, marked, ok bool) {
	line = oneLine(raw)
	if strings.HasPrefix(line, "```") {
		return "", false, false
	}
	if t := strings.TrimLeft(line, "#"); t != line {
		line, marked = strings.TrimSpace(t), true
	}
	for _, w := range []string{"**", "__"} {
		if len(line) > 2*len(w) && strings.HasPrefix(line, w) && strings.HasSuffix(line, w) {
			line, marked = strings.TrimSpace(line[len(w):len(line)-len(w)]), true
		}
	}
	if len(line) > 2 && line[0] == '*' && line[len(line)-1] == '*' {
		return "", false, false // *guitar solo*: a direction, not a lyric
	}
	return line, marked, true
}

// isHeading reports whether a line names a section without being a tag: "Chorus:", or a marked "Verse 1".
func isHeading(line string, marked bool) (string, bool) {
	name, colon := strings.CutSuffix(line, ":")
	return name, (colon || marked) && sectionName.MatchString(name)
}

// listMarker finds the marker the answer's lines carry as a list, or nil. A marker counts as list numbering only
// when more than half of the sung lines, and at least two, begin with the same kind of it; numbers must also count
// up from 1, starting over at most. Anything less is taken as written: a line or two that begin with a date or a
// dash of speech are sung that way.
func listMarker(raws []string) *regexp.Regexp {
	var sung []string
	for _, raw := range raws {
		line, marked, ok := unmark(raw)
		if m := leadingTag.FindStringSubmatch(line); m != nil {
			line = m[2] // words behind a tag are a line of their own
		}
		if _, heading := isHeading(line, marked); !ok || line == "" || heading || IsTag(line) {
			continue
		}
		sung = append(sung, line)
	}
	enough := func(n int) bool { return n >= 2 && 2*n > len(sung) }

	numbered, next, counting := 0, 1, true
	for _, line := range sung {
		m := numberMarker.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		numbered++
		// A list counts 1, 2, 3 and may start over with each section.
		if n, _ := strconv.Atoi(m[1]); n != next && n != 1 {
			counting = false
		} else {
			next = n + 1
		}
	}
	if counting && enough(numbered) {
		return numberMarker
	}
	for _, bullet := range bulletMarkers {
		n := 0
		for _, line := range sung {
			if bullet.MatchString(line) {
				n++
			}
		}
		if enough(n) {
			return bullet
		}
	}
	return nil
}

// lyricLines cleans one line as the model wrote it; it yields no line for a code fence or a stage direction, and
// two for a tag with words behind it. marker is the list marker to take off, nil for none.
func lyricLines(raw string, marker *regexp.Regexp, avoid []string) []string {
	line, marked, ok := unmark(raw)
	if !ok {
		return nil
	}
	if marker != nil {
		line = strings.TrimSpace(marker.ReplaceAllString(line, ""))
	}
	if name, heading := isHeading(line, marked); heading {
		line = "[" + name + "]"
	}
	if m := leadingTag.FindStringSubmatch(line); m != nil {
		return append([]string{cleanTag(m[1], avoid)}, lyricLines(m[2], marker, avoid)...)
	}
	if IsTag(line) {
		return []string{cleanTag(line, avoid)}
	}
	return []string{line}
}

// cleanTag normalises a section tag to "[Section - Note, Note]" and drops notes that are negatives or name
// something excluded: the music model reads a note as a wish, and "No Autotune" as a wish for autotune.
func cleanTag(tag string, avoid []string) string {
	inner := strings.TrimSpace(tag[1 : len(tag)-1])
	loc := tagDash.FindStringIndex(inner)
	if loc == nil {
		return "[" + inner + "]"
	}
	section := strings.TrimSpace(inner[:loc[0]])
	var notes []string
	for note := range strings.SplitSeq(inner[loc[1]:], ",") {
		if note = strings.TrimSpace(note); note != "" && !unwanted(note, avoid) {
			notes = append(notes, note)
		}
	}
	if section == "" || len(notes) == 0 {
		return "[" + strings.TrimSpace(section+" "+strings.Join(notes, ", ")) + "]"
	}
	return "[" + section + " - " + strings.Join(notes, ", ") + "]"
}

// hasSection reports whether the lyrics have at least one tagged section.
func hasSection(lyrics string) bool {
	for line := range strings.SplitSeq(lyrics, "\n") {
		if IsTag(line) {
			return true
		}
	}
	return false
}

// negation matches wording that names a thing in order to rule it out, in English and German.
var negation = regexp.MustCompile(`(?i)(^|[^\p{L}])(no|not|without|never|free of|free from|avoid|avoids|avoiding|exclude|excludes|excluding|kein|keine|keinen|keiner|keinem|ohne|nicht|nie|niemals)([^\p{L}]|$)|n't([^\p{L}]|$)|\bnon-\w|-free([^\p{L}]|$)`)

// squash reduces text to its letters and digits, lowercased, so that "Trap-Hi-Hats" and "trap hi hats" compare
// equal. Only for comparing whole names: a search inside squashed text finds words that are not there.
func squash(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, s)
}

// unwanted reports whether a phrase is a negative or names something to avoid.
func unwanted(phrase string, avoid []string) bool {
	if negation.MatchString(phrase) {
		return true
	}
	words := strings.FieldsFunc(strings.ToLower(phrase), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	for _, a := range avoid {
		if namesTerm(words, squash(a)) {
			return true
		}
	}
	return false
}

const (
	// termMin is the least a term needs to count as a name at all.
	termMin = 3
	// stemMin is the least a term needs to also match as the beginning of a longer word.
	stemMin = 4
)

// namesTerm reports whether a phrase's words name the squashed term. The term must begin where a word begins and
// cover whole words from there, written together or apart ("Auto-Tune" is "autotune", "trap hi hats" is
// "Trap-Hi-Hats"), give or take a plural ending. It never matches inside a word or across the end of one: "rap"
// is not in "trap-style" and not in "extra punchy".
//
// A term of stemMin letters and more also matches as the beginning of its last word, which catches inflections
// and compounds ("autotuned", "Saxofonsolo"). A shorter one does not: "rap" would take "rapid" and "raptor" with
// it, so "rapped" is left to the model's own wording of the exclusion.
func namesTerm(words []string, term string) bool {
	n := utf8.RuneCountInString(term)
	if n < termMin {
		return false
	}
	for i := range words {
		run := ""
		for _, w := range words[i:] {
			run += w
			if run == term || run == term+"s" || run == term+"es" || run+"s" == term {
				return true
			}
			if len(run) >= len(term) {
				if n >= stemMin && strings.HasPrefix(run, term) {
					return true
				}
				break
			}
		}
	}
	return false
}

var exclusionLead = regexp.MustCompile(`(?i)^\s*(bitte\s+|please\s+)?(kein(e[nrm]?)?|ohne|nie(mals)?|nicht|no|without|never|not)\s+`)

// avoidTerms names what the exclusions rule out, from their own wording ("kein Autotune" names "Autotune") and
// from the English names the model gave for them.
func avoidTerms(exclusions, named []string) []string {
	var out []string
	for _, e := range exclusions {
		if lead := exclusionLead.FindString(e); lead != "" {
			out = append(out, e[len(lead):])
		}
	}
	for _, n := range named {
		// A model that lists half the vocabulary would strip the caption bare; a name is a word or three.
		if len(strings.Fields(n)) <= 4 {
			out = append(out, n)
		}
	}
	return out
}

var (
	bracketed = regexp.MustCompile(`\[[^\]]*\]`)
	tempoWord = regexp.MustCompile(`(?i)(?:\b(?:at|around|about|roughly)\s+|~\s*)?\b(\d{2,3})\s*bpm\b`)
	// A key counts as named only where the wording says so ("in A minor", "key of F# minor") or where it is a
	// phrase of its own (keyPhrase): "a major-label sheen" is not a key.
	keyWord   = regexp.MustCompile(`(?i)\b(?:in|key of|key:)\s+(?:the\s+key\s+of\s+)?(?-i:[A-G])(?:#|♯|♭|b|\s?sharp|\s?flat)?[ -](?:major|minor)\b`)
	keyPhrase = regexp.MustCompile(`^[A-G](?:#|♯|♭|b)?[ -](?i:major|minor)$`)
	metreWord = regexp.MustCompile(`(?i)(?:\bin\s+)?\b\d{1,2}/\d{1,2}(?:\s+time)?\b`)
)

// cleanCaption flattens a caption to one line without section tags, quotes, emoji, or words for what goes to the
// music model as a value (tempo, key, metre). It returns the tempo the caption named, or 0.
func cleanCaption(s string) (string, int) {
	s = stripPictographs(bracketed.ReplaceAllString(s, " "))
	bpm := 0
	if m := tempoWord.FindStringSubmatch(s); m != nil {
		bpm, _ = strconv.Atoi(m[1])
	}
	for _, re := range []*regexp.Regexp{tempoWord, keyWord, metreWord} {
		s = re.ReplaceAllString(s, "")
	}
	s = strings.Trim(oneLine(s), `"“”„ `)
	return rebuild(s, keyPhrase.MatchString), bpm
}

// phrase is one piece of a caption with the separator that followed it: "," or ";" within a sentence, "." at its end.
type phrase struct {
	text string
	sep  byte
}

func phrases(caption string) []phrase {
	var out []phrase
	pos := 0
	for _, loc := range phraseEnd.FindAllStringIndex(caption, -1) {
		out = append(out, phrase{strings.TrimSpace(caption[pos:loc[0]]), caption[loc[0]]})
		pos = loc[1]
	}
	if rest := strings.TrimSpace(caption[pos:]); rest != "" {
		if cut, ok := strings.CutSuffix(rest, "."); ok {
			out = append(out, phrase{strings.TrimSpace(cut), '.'})
		} else {
			out = append(out, phrase{rest, 0})
		}
	}
	return out
}

// unwantedPhrases lists the phrases of a caption that are negatives or name something to avoid.
func unwantedPhrases(caption string, avoid []string) []string {
	var bad []string
	for _, p := range phrases(caption) {
		if unwanted(p.text, avoid) {
			bad = append(bad, p.text)
		}
	}
	return bad
}

// dropUnwanted removes those phrases and keeps the rest readable.
func dropUnwanted(caption string, avoid []string) string {
	return rebuild(caption, func(p string) bool { return unwanted(p, avoid) })
}

// rebuild joins a caption's phrases again without the empty ones and those drop names. A sentence still ends
// where it did when its last phrase goes.
func rebuild(caption string, drop func(string) bool) string {
	var b strings.Builder
	sentence := true // the next phrase opens a sentence
	var pending byte // the separator owed before the next phrase
	for _, p := range phrases(caption) {
		gone := p.text == "" || drop(p.text)
		if !gone {
			t := p.text
			switch {
			case b.Len() == 0:
			case sentence:
				b.WriteString(". ")
			default:
				b.WriteString(string(pending) + " ")
			}
			if sentence {
				if r, size := utf8.DecodeRuneInString(t); size > 0 && b.Len() > 0 {
					t = string(unicode.ToUpper(r)) + t[size:]
				}
			}
			b.WriteString(t)
			sentence, pending = false, p.sep
		}
		if p.sep == '.' {
			sentence = true
		}
	}
	out := b.String()
	if sentence && strings.Contains(out, ". ") {
		out += "." // a caption written as sentences ends like one
	}
	return out
}

var keyscale = regexp.MustCompile(`(?i)^([A-G])\s*(#|♯|♭|b|-?\s?sharp|-?\s?flat)?[\s-]*(major|minor|maj|min|m)$`)

// CleanKeyscale spells a key the way the music model takes it ("A minor", "F# minor", "B♭ major"), or returns ""
// for anything it cannot read: the model then chooses the key.
func CleanKeyscale(s string) string {
	m := keyscale.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return ""
	}
	note := strings.ToUpper(m[1])
	switch acc := strings.ToLower(strings.TrimLeft(m[2], "- ")); acc {
	case "#", "♯", "sharp":
		note += "#"
	case "b", "♭", "flat":
		note += "♭"
	}
	mode := "major"
	if strings.HasPrefix(strings.ToLower(m[3]), "m") && !strings.HasPrefix(strings.ToLower(m[3]), "maj") {
		mode = "minor"
	}
	return note + " " + mode
}

// cleanBPM keeps a tempo a song can have, else 0.
func cleanBPM(n int) int {
	if n < 40 || n > 220 {
		return 0
	}
	return n
}

// cleanBeats keeps a metre the music model knows, else 0.
func cleanBeats(n int) int {
	switch n {
	case 3, 4, 6:
		return n
	}
	return 0
}

// cleanSeconds brings a wished length into what the music model can make; 0 stays "the model decides".
func cleanSeconds(n int) int {
	if n <= 0 {
		return 0
	}
	return min(max(n, 30), 600)
}

var langCode = regexp.MustCompile(`^[a-z]{2,3}$`)

// cleanLanguage keeps a language code, else "" and the music model detects the language.
func cleanLanguage(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if i := strings.IndexAny(s, "-_"); i > 0 {
		s = s[:i]
	}
	if !langCode.MatchString(s) {
		return ""
	}
	return s
}

// cleanNames trims names, drops blanks, duplicates and names already taken (compared without case, spaces and
// punctuation), and keeps at most limit.
func cleanNames(in, taken []string, limit int) []string {
	seen := map[string]bool{}
	for _, t := range taken {
		seen[squash(t)] = true
	}
	out := make([]string, 0, limit)
	for _, s := range in {
		s = swiss(oneLine(stripPictographs(s)))
		s = strings.TrimSpace(strings.Trim(s, `"“”„«»*`))
		key := squash(s)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, s)
		if len(out) == limit {
			break
		}
	}
	return out
}
