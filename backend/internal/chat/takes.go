package chat

import (
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/trick77/jamsession/backend/internal/api"
	"github.com/trick77/jamsession/backend/internal/store"
)

const (
	// missingShown and sectionsShown cap what the model is told about a take: it is sent with every turn.
	missingShown  = 3
	sectionsShown = 12
	// quoteClip is how much of a line or a heading is quoted.
	quoteClip = 60
)

// numbered is a take with the number the person sees on its card: "Recording 2" is the second take of its
// recording, whatever became of the first. That number comes again on every recording's card, so the model is
// given the recording's number with it: only the two together name one take.
type numbered struct {
	take store.Take
	rec  store.Recording
	// recording is the recording's place among takeRecordings, from 1.
	recording int
	number    int
}

// label names the take in what the model reads about the song.
func (n numbered) label() string {
	return fmt.Sprintf("recording %d, take %d", n.recording, n.number)
}

// of names the take within a sentence.
func (n numbered) of() string {
	return fmt.Sprintf("take %d of recording %d", n.number, n.recording)
}

// takeRecordings are the song's recordings that have takes, oldest first. Their place in that order is the
// recording's number for the model: recording 1 is the first card of takes the person got.
func takeRecordings(th store.Thread) []store.Recording {
	var out []store.Recording
	for _, r := range th.Recordings {
		if len(r.Takes) > 0 {
			out = append(out, r)
		}
	}
	return out
}

// takeByID finds a take of the song.
func takeByID(th store.Thread, id string) (numbered, bool) {
	if id == "" {
		return numbered{}, false
	}
	for i, r := range takeRecordings(th) {
		for j, t := range r.Takes {
			if t.ID == id {
				return numbered{take: t, rec: r, recording: i + 1, number: j + 1}, true
			}
		}
	}
	return numbered{}, false
}

// finished reports whether a take can be heard, and so be recorded on from.
func finished(t store.Take) bool {
	return t.Status == store.TakeDone && t.HasAudio
}

// clock is a time in a take as the person reads it: m:ss.
func clock(seconds float64) string {
	s := int(math.Max(seconds, 0))
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

// sung reports whether the listening found the line in the take.
func sung(l store.Line) bool {
	return l.State == store.LineSure || l.State == store.LineUnsure
}

// heard says what the listening found in a take: how much of the text it sings and the first lines it leaves
// out. "" while that is unknown.
func heard(t store.Take, missing bool) string {
	if t.Fidelity < 0 {
		return ""
	}
	if len(t.Lines) == 0 {
		return fmt.Sprintf("sings about %.0f%% of the text", t.Fidelity*100)
	}
	n := 0
	var left []string
	for _, l := range t.Lines {
		if sung(l) {
			n++
			continue
		}
		if len(left) < missingShown {
			q := fmt.Sprintf("%q", clip(l.Text, quoteClip))
			if sec := clip(l.Section, quoteClip); sec != "" {
				q += " (" + sec + ")"
			}
			left = append(left, q)
		}
	}
	out := fmt.Sprintf("sings %d of %d lines", n, len(t.Lines))
	if gone := len(t.Lines) - n; missing && gone > 0 {
		out += "; not sung: " + strings.Join(left, ", ")
		if gone > len(left) {
			out += fmt.Sprintf(" and %d more", gone-len(left))
		}
	}
	return out
}

// sectionStarts lists where each section of the text begins in the take: the first line of it that is sung. A
// heading that comes twice (a chorus) is listed twice. "" when no line has a time.
func sectionStarts(lines []store.Line) string {
	var parts []string
	more := 0
	for i := 0; i < len(lines); {
		// One section is a run of lines under the same heading.
		j := i
		for j < len(lines) && lines[j].Section == lines[i].Section {
			j++
		}
		for _, l := range lines[i:j] {
			if !sung(l) {
				continue
			}
			if len(parts) == sectionsShown {
				more++
				break
			}
			name := clip(l.Section, quoteClip)
			if name == "" {
				name = "(no heading)"
			}
			parts = append(parts, name+" "+clock(l.Start))
			break
		}
		i = j
	}
	if more > 0 {
		parts = append(parts, fmt.Sprintf("and %d more", more))
	}
	return strings.Join(parts, ", ")
}

// takeLines describe for the model the take that counts and, briefly, the takes of the newest recording: their
// numbers and lengths, which record_from needs, and what the listening heard in them. Every line names the
// recording by its number: take numbers alone come again on every recording.
func takeLines(th store.Thread) [][2]string {
	var out [][2]string
	cur, hasCur := takeByID(th, th.Song.TakeID)
	if hasCur {
		desc := cur.label()
		if cur.take.Seconds > 0 {
			desc += ", " + clock(cur.take.Seconds) + " long"
		}
		if h := heard(cur.take, true); h != "" {
			desc += ". The app heard: " + h
		}
		out = append(out, [2]string{"Take that counts", desc})
		if s := sectionStarts(cur.take.Lines); s != "" {
			out = append(out, [2]string{"Its sections start at", s})
		}
	}
	if recs := takeRecordings(th); len(recs) > 0 {
		n := len(recs)
		var parts []string
		for i, t := range recs[n-1].Takes {
			if !finished(t) || (hasCur && t.ID == cur.take.ID) {
				continue
			}
			p := fmt.Sprintf("take %d", i+1)
			if t.Seconds > 0 {
				p += " (" + clock(t.Seconds) + ")"
			}
			if h := heard(t, false); h != "" {
				p += " " + h
			}
			parts = append(parts, p)
		}
		if len(parts) > 0 {
			what := "takes"
			if hasCur {
				what = "other takes"
			}
			label := fmt.Sprintf("Recording %d's %s (the latest recording)", n, what)
			out = append(out, [2]string{label, strings.Join(parts, "; ")})
		}
	}
	return out
}

// momentMarks are the moments in takes the message points at.
func momentMarks(marks []api.Mark) []api.Mark {
	var out []api.Mark
	for _, m := range marks {
		if m.Kind == api.MarkMoment && m.Ref != "" {
			out = append(out, m)
		}
	}
	return out
}

// recordFromArgs is what record_from is called with.
type recordFromArgs struct {
	Recording int      `json:"recording"`
	Take      int      `json:"take"`
	Seconds   *float64 `json:"seconds"`
}

// retakeModel is the music model whose takes can be recorded on from a point; the others can only record a whole
// song.
const retakeModel = "flash"

// takeNumbered finds the take the model means. A take's number comes again on every recording, so:
//   - without a recording, a take the message marks wins: the one of that number, else the first marked;
//   - with a recording it is that recording's take of that number;
//   - a number alone is what the person read off a card, and the card they mean is the one they last got: the
//     newest recording that has a finished take of that number;
//   - nothing at all is the take that counts.
//
// why is a refusal when there is none.
func (t *turn) takeNumbered(th store.Thread, recording, number int) (found numbered, why string) {
	recs := takeRecordings(th)
	at := func(rec, take int) numbered {
		return numbered{take: recs[rec-1].Takes[take-1], rec: recs[rec-1], recording: rec, number: take}
	}
	cur, hasCur := takeByID(th, th.Song.TakeID)
	if recording != 0 {
		if recording < 1 || recording > len(recs) {
			return numbered{}, refusal("there is no recording %d; %s", recording, knownTakes(th))
		}
		takes := len(recs[recording-1].Takes)
		switch {
		case number == 0 && hasCur && cur.recording == recording:
			return cur, ""
		case number == 0 && takes == 1:
			return at(recording, 1), ""
		case number == 0:
			return numbered{}, refusal("no take given. Recording %d has %d takes: pass the number of the one to keep "+
				"the beginning of", recording, takes)
		case number < 1 || number > takes:
			return numbered{}, refusal("recording %d has no take %d, it has %d; %s", recording, number, takes, knownTakes(th))
		}
		return at(recording, number), ""
	}
	var marked []numbered
	for _, m := range momentMarks(t.job.msg.Marks) {
		if nt, ok := takeByID(th, m.Ref); ok {
			marked = append(marked, nt)
		}
	}
	for _, nt := range marked {
		if nt.number == number {
			return nt, ""
		}
	}
	if len(marked) > 0 {
		return marked[0], ""
	}
	if number == 0 {
		if hasCur {
			return cur, ""
		}
		return numbered{}, refusal("no take given. Pass the recording and the number of the take to keep the "+
			"beginning of; %s", knownTakes(th))
	}
	// The newest take of that number that can be heard, else any there is, so that the refusal can say what is
	// wrong with it.
	var other *numbered
	for rec := len(recs); rec >= 1; rec-- {
		if number < 1 || number > len(recs[rec-1].Takes) {
			continue
		}
		nt := at(rec, number)
		if finished(nt.take) {
			return nt, ""
		}
		if other == nil {
			other = &nt
		}
	}
	if other != nil {
		return *other, ""
	}
	return numbered{}, refusal("there is no take %d; %s", number, knownTakes(th))
}

// knownTakes names the takes record_from can start from, for a refusal the model can act on: those of the newest
// recording that has any.
func knownTakes(th store.Thread) string {
	recs := takeRecordings(th)
	for i := len(recs) - 1; i >= 0; i-- {
		var parts []string
		for j, tk := range recs[i].Takes {
			if finished(tk) && len(parts) < maxVariants {
				parts = append(parts, fmt.Sprintf("take %d (%s long)", j+1, clock(tk.Seconds)))
			}
		}
		if len(parts) > 0 {
			return fmt.Sprintf("the newest finished ones are in recording %d: %s", i+1, strings.Join(parts, ", "))
		}
	}
	return "the song has no finished recording yet"
}

// outside refuses a point that does not lie inside the take.
func outside(src numbered) string {
	length := ""
	if src.take.Seconds > 0 {
		length = fmt.Sprintf(" Take %d of recording %d is %s long (%.0f seconds).",
			src.number, src.recording, clock(src.take.Seconds), src.take.Seconds)
	}
	return refusal("seconds must be a point inside the take, after its start and before its end.%s To record "+
		"the whole song again use %s", length, toolRecord)
}

// noRetake refuses for a music model that can only record a whole song.
func noRetake() string {
	return refusal("the music model in use cannot record from a point on, only a whole song. Tell the person "+
		"so in plain words and offer to record the whole song again (%s)", toolRecord)
}

// recordFrom queues takes that keep the beginning of a take and record the rest again.
func (t *turn) recordFrom(a recordFromArgs) (string, error) {
	if t.recorded {
		return "A recording was already started in this turn; no second one was queued.", nil
	}
	th, err := t.c.store.Thread(t.ctx, t.songID)
	if err != nil {
		return "", err
	}
	src, why := t.takeNumbered(th, a.Recording, a.Take)
	if why != "" {
		return why, nil
	}
	switch {
	case src.take.Status == store.TakeQueued || src.take.Status == store.TakeRunning:
		return refusal("%s is still being recorded; it can be recorded on from only once it is done. Tell the "+
			"person to ask again when it is there", src.of()), nil
	case !finished(src.take):
		return refusal("%s was never finished, there is nothing of it to keep; %s", src.of(), knownTakes(th)), nil
	}
	// The point is the model's, read off the mark or the section times; a call without one takes the mark's.
	var seconds float64
	switch {
	case a.Seconds != nil:
		seconds = *a.Seconds
	default:
		for _, m := range momentMarks(t.job.msg.Marks) {
			if m.Ref == src.take.ID {
				seconds = m.Seconds
				break
			}
		}
	}
	if math.IsNaN(seconds) || seconds <= 0 || (src.take.Seconds > 0 && seconds >= src.take.Seconds) {
		return outside(src), nil
	}
	// Asked last, it goes to the worker. A model that is not known (the Mac is away) is tried: the queue knows.
	if model := t.c.rec.Status(t.ctx).Model; model != "" && !strings.Contains(strings.ToLower(model), retakeModel) {
		return noRetake(), nil
	}
	// The music service makes exactly one take of a retake. The queue checks the take once more against what it
	// knows itself; what it refuses is said to the model like the refusals above, anything else fails the turn.
	_, err = t.c.rec.Retake(t.ctx, t.songID, src.take.ID, seconds, 1)
	switch {
	case errors.Is(err, api.ErrNoRetake):
		return noRetake(), nil
	case errors.Is(err, api.ErrOutside):
		return outside(src), nil
	case errors.Is(err, api.ErrNoTake):
		return refusal("%s cannot be recorded on from, there is nothing of it to keep: it is not finished or its "+
			"sound is gone. Tell the person so in plain words and offer to record the whole song again (%s)",
			src.of(), toolRecord), nil
	case err != nil:
		return "", err
	}
	t.recorded = true
	t.changed()
	note := ""
	if src.rec.LyricsID != th.Song.LyricsID || src.rec.StyleID != th.Song.StyleID {
		note = fmt.Sprintf(" It is recorded from the text and style %s was made from, NOT from those that count "+
			"now: a changed text or style is heard only in a whole new recording (%s).", src.of(), toolRecord)
	}
	if other := otherTune(th, src.rec); other != "" {
		note += fmt.Sprintf(" %s was %s, and the new take is too.", src.of(), other)
	}
	at := clock(seconds)
	return fmt.Sprintf("Recording from %s of %s started: one new take. The beginning up to %s is kept as it is, "+
		"the rest is recorded again; it takes a few minutes. The new take does NOT replace anything: %s stays "+
		`until the person takes the new one over with "Use this".%s`,
		at, src.of(), at, src.of(), note), nil
}
