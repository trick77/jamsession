package chat

import (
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

// numbered is a take with the number the person sees on its card: "Aufnahme 2" is the second take of its
// recording, whatever became of the first. The number is unique only within a recording.
type numbered struct {
	take   store.Take
	rec    store.Recording
	number int
}

// takeByID finds a take of the song.
func takeByID(th store.Thread, id string) (numbered, bool) {
	if id == "" {
		return numbered{}, false
	}
	for _, r := range th.Recordings {
		for i, t := range r.Takes {
			if t.ID == id {
				return numbered{take: t, rec: r, number: i + 1}, true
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
// numbers and lengths, which record_from needs, and what the listening heard in them.
func takeLines(th store.Thread) [][2]string {
	var out [][2]string
	cur, hasCur := takeByID(th, th.Song.TakeID)
	if hasCur {
		desc := fmt.Sprintf("take %d", cur.number)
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
	if n := len(th.Recordings); n > 0 {
		var parts []string
		for i, t := range th.Recordings[n-1].Takes {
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
			label := "Latest recording's takes"
			if hasCur {
				label = "Latest recording's other takes"
			}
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
	Take    int      `json:"take"`
	Seconds *float64 `json:"seconds"`
}

// retakeModel is the music model whose takes can be recorded on from a point; the others can only record a whole
// song.
const retakeModel = "flash"

// takeNumbered finds the take the model means by its number. The number counts within a recording, so several
// takes may carry it: the one the message marks wins, then the one that counts, then the newest that can be
// heard. Without a number it is the marked take, else the one that counts. why is a refusal when there is none.
func (t *turn) takeNumbered(th store.Thread, number int) (found numbered, why string) {
	var marked []numbered
	for _, m := range momentMarks(t.job.msg.Marks) {
		if nt, ok := takeByID(th, m.Ref); ok {
			marked = append(marked, nt)
		}
	}
	cur, hasCur := takeByID(th, th.Song.TakeID)
	if number == 0 {
		switch {
		case len(marked) > 0:
			return marked[0], ""
		case hasCur:
			return cur, ""
		}
		return numbered{}, refusal("no take given. Pass the number of the take to keep the beginning of; %s", knownTakes(th))
	}
	for _, nt := range marked {
		if nt.number == number {
			return nt, ""
		}
	}
	if hasCur && cur.number == number {
		return cur, ""
	}
	// What is left is a number said in words: the newest take of that number that can be heard, else any there is,
	// so that the refusal can say what is wrong with it.
	var other *numbered
	for i := len(th.Recordings) - 1; i >= 0; i-- {
		r := th.Recordings[i]
		if number < 1 || number > len(r.Takes) {
			continue
		}
		nt := numbered{take: r.Takes[number-1], rec: r, number: number}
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

// knownTakes names the takes record_from can start from, for a refusal the model can act on.
func knownTakes(th store.Thread) string {
	var parts []string
	for i := len(th.Recordings) - 1; i >= 0 && len(parts) < maxVariants; i-- {
		for j, tk := range th.Recordings[i].Takes {
			if finished(tk) {
				parts = append(parts, fmt.Sprintf("take %d (%s long)", j+1, clock(tk.Seconds)))
			}
		}
		if len(parts) > 0 {
			break // the newest recording that has any; older ones carry the same numbers
		}
	}
	if len(parts) == 0 {
		return "the song has no finished recording yet"
	}
	return "the newest finished ones are: " + strings.Join(parts, ", ")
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
	src, why := t.takeNumbered(th, a.Take)
	if why != "" {
		return why, nil
	}
	switch {
	case src.take.Status == store.TakeQueued || src.take.Status == store.TakeRunning:
		return refusal("take %d is still being recorded; it can be recorded on from only once it is done. Tell the "+
			"person to ask again when it is there", src.number), nil
	case !finished(src.take):
		return refusal("take %d was never finished, there is nothing of it to keep; %s", src.number, knownTakes(th)), nil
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
		length := ""
		if src.take.Seconds > 0 {
			length = fmt.Sprintf(" Take %d is %s long (%.0f seconds).", src.number, clock(src.take.Seconds), src.take.Seconds)
		}
		return refusal("seconds must be a point inside the take, after its start and before its end.%s To record "+
			"the whole song again use %s", length, toolRecord), nil
	}
	// Asked last, it goes to the worker. A model that is not known (the Mac is away) is tried: the queue knows.
	if model := t.c.rec.Status(t.ctx).Model; model != "" && !strings.Contains(strings.ToLower(model), retakeModel) {
		return refusal("the music model in use cannot record from a point on, only a whole song. Tell the person "+
			"so in plain words and offer to record the whole song again (%s)", toolRecord), nil
	}
	// The music service makes exactly one take of a retake.
	if _, err := t.c.rec.Retake(t.ctx, t.songID, src.take.ID, seconds, 1); err != nil {
		return "", err
	}
	t.recorded = true
	t.changed()
	note := ""
	if src.rec.LyricsID != th.Song.LyricsID || src.rec.StyleID != th.Song.StyleID {
		note = fmt.Sprintf(" It is recorded from the text and style take %d was made from, NOT from those that count "+
			"now: a changed text or style is heard only in a whole new recording (%s).", src.number, toolRecord)
	}
	at := clock(seconds)
	return fmt.Sprintf("Recording from %s of take %d started: one new take. The beginning up to %s is kept as it is, "+
		"the rest is recorded again; it takes a few minutes. The new take does NOT replace anything: take %d stays "+
		`until the person takes the new one over with "Übernehmen".%s`,
		at, src.number, at, src.number, note), nil
}
