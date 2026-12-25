package render

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/trick77/ship/kit/logging"

	"github.com/trick77/jamsession/backend/internal/store"
	"github.com/trick77/jamsession/backend/internal/workerapi"
)

// sung reports whether lyrics have a line to sing: one that is neither blank nor a [heading]. An instrumental's
// text may still carry its sections.
func sung(lyrics string) bool {
	for line := range strings.SplitSeq(lyrics, "\n") {
		line = strings.TrimSpace(line)
		if line != "" && (!strings.HasPrefix(line, "[") || !strings.HasSuffix(line, "]")) {
			return true
		}
	}
	return false
}

// wantLines queues a take whose audio just arrived for listening, when it has a text to listen for and the worker
// can listen. A worker without the aligner would never answer: the take stays as it is, with nothing pending.
func (q *Queue) wantLines(ctx context.Context, log *slog.Logger, rec store.Recording, t store.Take) {
	if rec.LyricsID == "" {
		return
	}
	// The take is over and not looked at again: a cancel or a shutdown arriving now must not cost it its lines.
	sctx := context.WithoutCancel(ctx)
	lyrics, err := q.st.Lyrics(sctx, rec.LyricsID)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			log.ErrorContext(ctx, "read the text to listen for", logging.Err(err))
		}
		return
	}
	if !sung(lyrics.Body) {
		return
	}
	cctx, cancel := context.WithTimeout(ctx, q.o.CallTimeout)
	info, err := q.w.Info(cctx)
	cancel()
	// No answer says nothing about the aligner: the take is queued, and a worker without one fails it with its
	// 501 when asked.
	if err == nil && !info.Lines {
		return
	}
	if err := q.st.QueueAlign(sctx, t.ID); err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			log.ErrorContext(ctx, "queue the take for listening", logging.Err(err))
		}
		return
	}
	q.wakeListening()
}

// wakeListening makes the listening loop look again: a take waits for it, or a recording it waited for ended.
func (q *Queue) wakeListening() {
	select {
	case q.alignWake <- struct{}{}:
	default:
	}
}

// rendering reports whether the queue works on a recording: the Mac renders for it, or is about to.
func (q *Queue) rendering() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.current != ""
}

// anyLanguage is what the worker is sent for a language nobody can name: its aligner then detects it.
const anyLanguage = "auto"

// twoLetters are the three-letter codes (ISO 639-2, both spellings) of the languages most sung, by the two letters
// the aligner knows them under.
var twoLetters = map[string]string{
	"deu": "de", "ger": "de",
	"eng": "en",
	"fra": "fr", "fre": "fr",
	"ita": "it",
	"spa": "es",
	"por": "pt",
	"nld": "nl", "dut": "nl",
}

// listenLanguage is the lyrics' language as the worker takes it for listening: the code in lower case, two letters
// for the common three-letter ones, a region kept as it is written ("pt-BR"). Whatever is no such code, an empty
// language first of all, is anyLanguage: the worker turns down a language it cannot read, and the take would
// never get its lines.
func listenLanguage(code string) string {
	parts := strings.Split(strings.ReplaceAll(strings.TrimSpace(code), "_", "-"), "-")
	lang := strings.ToLower(parts[0])
	if two, ok := twoLetters[lang]; ok {
		lang = two
	}
	if len(lang) != 2 && len(lang) != 3 {
		return anyLanguage
	}
	for _, c := range lang {
		if c < 'a' || c > 'z' {
			return anyLanguage
		}
	}
	// A region that is none is left out, the language stands without it.
	for _, part := range parts[1:] {
		if part == "" {
			return lang
		}
		for _, c := range part {
			if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') {
				return lang
			}
		}
	}
	return strings.Join(append([]string{lang}, parts[1:]...), "-")
}

// listen works off the takes that wait to be listened to, one at a time and the oldest first, until ctx ends. A
// take it was listening to then waits again. None is claimed while a recording is worked on: listening and
// rendering share the Mac's GPU, and the recording goes first. The end of every recording wakes the loop.
func (q *Queue) listen(ctx context.Context) {
	retry := q.backoff()
	// What a crash left marked running nobody listens to any more.
	for {
		err := q.st.RequeueAligns(ctx)
		if err == nil {
			break
		}
		if ctx.Err() != nil {
			return
		}
		q.log.ErrorContext(ctx, "requeue the listenings", logging.Err(err))
		if !sleep(ctx, retry.next()) {
			return
		}
	}
	retry.reset()
	// timeouts counts, per take, the listenings in a row that ran out of time. In memory only, as work's tries.
	timeouts := map[string]int{}
	for ctx.Err() == nil {
		if q.rendering() {
			// Waited for, however long: no try of any take is counted meanwhile.
			select {
			case <-ctx.Done():
			case <-q.alignWake:
			}
			continue
		}
		t, ok, err := q.st.ClaimAlign(ctx)
		switch {
		case err != nil:
			if ctx.Err() == nil {
				q.log.ErrorContext(ctx, "claim a take to listen to", logging.Err(err))
				sleep(ctx, retry.next())
			}
		case ok:
			if q.hear(ctx, t, timeouts) {
				retry.reset()
			} else {
				sleep(ctx, retry.next())
			}
		default:
			retry.reset()
			select {
			case <-ctx.Done():
			case <-q.alignWake:
			}
		}
	}
}

// unheard reports whether err is the worker saying that listening to this take brings nothing, now or later: no
// aligner (501), a take or text it cannot use, an aligner that broke (502), an answer nobody can read. Not ready
// and no answer at all are worth waiting for.
func unheard(err error) bool {
	var se *StatusError
	if errors.As(err, &se) {
		return se.Code != http.StatusServiceUnavailable && se.Code != http.StatusRequestTimeout &&
			se.Code != http.StatusTooManyRequests
	}
	return undecodable(err)
}

// hear listens to one claimed take and stores what was found; false when the take went back to the queue and the
// loop should wait before it asks again.
func (q *Queue) hear(ctx context.Context, t store.Take, timeouts map[string]int) bool {
	log := q.log.With("take", t.ID)
	q.n.Changed(t.SongID)

	rec, err := q.st.Recording(ctx, t.RecordingID)
	var lyrics store.Lyrics
	if err == nil {
		if rec.LyricsID == "" || t.WorkerRef == "" {
			return q.unhearable(ctx, log, t, timeouts, errors.New("no text or no take at the worker"))
		}
		lyrics, err = q.st.Lyrics(ctx, rec.LyricsID)
	}
	if errors.Is(err, store.ErrNotFound) {
		// The song was deleted under the take: with the row gone this changes nothing.
		return q.unhearable(ctx, log, t, timeouts, err)
	}
	if err != nil {
		if ctx.Err() == nil {
			log.ErrorContext(ctx, "read what to listen for", logging.Err(err))
		}
		q.requeue(ctx, log, t)
		return false
	}

	cctx, cancel := context.WithTimeout(ctx, q.o.LinesTimeout)
	al, err := q.w.Lines(cctx, t.WorkerRef, workerapi.AlignRequest{Lyrics: lyrics.Body, Language: listenLanguage(lyrics.Language)})
	// An answer of the worker is never a listening that ran out of time: its 503 (the Mac renders, the aligner is
	// busy) is waited for without end and counts against nothing.
	var answered *StatusError
	timedOut := errors.Is(cctx.Err(), context.DeadlineExceeded) && !errors.As(err, &answered)
	cancel()
	switch {
	case err == nil:
	case ctx.Err() != nil:
		q.requeue(ctx, log, t)
		return false
	case unheard(err):
		return q.unhearable(ctx, log, t, timeouts, err)
	case timedOut:
		// A Mac that fell asleep over it looks the same as an aligner that never ends: asked again, but not
		// without end, or the takes behind this one would never be listened to.
		timeouts[t.ID]++
		if n := timeouts[t.ID]; n >= q.o.MaxTries {
			return q.unhearable(ctx, log, t, timeouts, errors.New(gaveUp(n, err)))
		}
		log.WarnContext(ctx, "listening ran out of time, asking again", "tries", timeouts[t.ID])
		q.requeue(ctx, log, t)
		return false
	default:
		log.InfoContext(ctx, "the worker is not ready to listen, asking again", logging.Err(err))
		q.requeue(ctx, log, t)
		return false
	}
	delete(timeouts, t.ID)

	lines := make([]store.Line, 0, len(al.Lines))
	for _, l := range al.Lines {
		lines = append(lines, store.Line{Index: l.Index, Text: l.Text, Section: l.Section, Backing: l.Backing,
			State: l.State, Start: l.Start, End: l.End})
	}
	// Minutes of listening are not thrown away for a shutdown that arrives now.
	sctx := context.WithoutCancel(ctx)
	if err := q.st.SetLines(sctx, t.ID, lines, al.Fidelity, al.Extra); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return true // the song was deleted meanwhile
		}
		log.ErrorContext(ctx, "store the take's lines", logging.Err(err))
		q.requeue(ctx, log, t)
		return false
	}
	q.heard(sctx, log, t)
	return true
}

// unhearable ends the listening for a take as failed; always true, for hear.
func (q *Queue) unhearable(ctx context.Context, log *slog.Logger, t store.Take, timeouts map[string]int, why error) bool {
	delete(timeouts, t.ID)
	sctx := context.WithoutCancel(ctx)
	err := q.st.FailAlign(sctx, t.ID)
	if errors.Is(err, store.ErrNotFound) {
		return true
	}
	log.WarnContext(ctx, "no lines for the take", logging.Err(why))
	if err != nil {
		log.ErrorContext(ctx, "fail the listening", logging.Err(err))
	}
	q.heard(sctx, log, t)
	return true
}

// heard follows the end of a take's listening: it may have been the last thing its recording waited for.
func (q *Queue) heard(ctx context.Context, log *slog.Logger, t store.Take) {
	if _, err := q.rank(ctx, t.RecordingID); err != nil {
		log.ErrorContext(ctx, "say which take leads", "recording", t.RecordingID, logging.Err(err))
	}
	q.n.Changed(t.SongID)
}

// requeue puts the take being listened to back in the queue. Only one is ever marked running, so the store's
// sweep is exact.
func (q *Queue) requeue(ctx context.Context, log *slog.Logger, t store.Take) {
	if err := q.st.RequeueAligns(context.WithoutCancel(ctx)); err != nil {
		// It stays marked running until the next start.
		log.ErrorContext(ctx, "requeue the listening", logging.Err(err))
		return
	}
	q.n.Changed(t.SongID)
}

// rank says which take of a recording leads, once nothing can change that any more: every take is over and none
// waits to be listened to. Until then, and when nothing would change, it does nothing; true when it wrote.
//
// The song's current take follows: while it is still the one the queue itself picked from this recording, the
// leader takes its place, and the song is told. A take the user chose is never moved; the store decides that in
// the same transaction as the move.
func (q *Queue) rank(ctx context.Context, recordingID string) (bool, error) {
	rec, err := q.st.Recording(ctx, recordingID)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	// A recording that ended otherwise (cancelled) leaves takes open that nobody follows any more.
	live := rec.Status == store.RecordingQueued || rec.Status == store.RecordingRunning
	for _, t := range rec.Takes {
		if (live && open(t)) || t.Align == store.AlignQueued || t.Align == store.AlignRunning {
			return false, nil
		}
	}
	reasons := lead(rec.Takes)
	wrote := false
	for _, t := range rec.Takes {
		if reason, ok := reasons[t.ID]; ok && reason != t.Reason {
			wrote = true
		}
	}
	if wrote {
		if err := q.st.SetReasons(ctx, reasons); err != nil {
			return false, fmt.Errorf("recording %s: %w", recordingID, err)
		}
	}
	// Also when the reasons stood already: the queue's pick may be younger than they are, or the move failed last
	// time.
	leader := ""
	for id, reason := range reasons {
		if reason != "" {
			leader = id
		}
	}
	if rec.Led == "" || leader == "" || leader == rec.Led {
		return wrote, nil
	}
	moved, err := q.st.MoveLead(ctx, rec.ID, leader)
	if err != nil {
		return wrote, fmt.Errorf("recording %s: %w", recordingID, err)
	}
	if moved {
		q.n.Changed(rec.SongID)
	}
	return wrote || moved, nil
}

// lead gives every take with audio its reason: the one that sings most of the text says so, the others say
// nothing. Among equals the one that sings less beside the text leads, then the earlier one. Without a take that
// was listened to nobody leads.
func lead(takes []store.Take) map[string]string {
	reasons := map[string]string{}
	best := -1
	for i, t := range takes {
		if t.Audio == "" {
			continue
		}
		reasons[t.ID] = ""
		if t.Fidelity < 0 {
			continue
		}
		if best < 0 || t.Fidelity > takes[best].Fidelity ||
			(t.Fidelity == takes[best].Fidelity && t.Extra < takes[best].Extra) {
			best = i
		}
	}
	if best >= 0 {
		switch {
		case takes[best].Fidelity >= wholeFidelity:
			reasons[takes[best].ID] = reasonWhole
		case len(reasons) > 1:
			// "Most" needs somebody to compare with: a lone take says nothing.
			reasons[takes[best].ID] = reasonMost
		}
	}
	return reasons
}
