package render

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/trick77/ship/kit/logging"

	"github.com/trick77/jamsession/backend/internal/api"
	"github.com/trick77/jamsession/backend/internal/store"
	"github.com/trick77/jamsession/backend/internal/workerapi"
)

// tuneDir is where dropped recordings wait, below the data directory. Stored names start with it.
const tuneDir = "tunes"

// audioTypes are the kinds of audio file taken by their name's extension, with the type the worker is told.
var audioTypes = map[string]string{
	"mp3":  "audio/mpeg",
	"m4a":  "audio/mp4",
	"mp4":  "audio/mp4",
	"aac":  "audio/aac",
	"flac": "audio/flac",
	"wav":  "audio/wav",
	"ogg":  "audio/ogg",
	"oga":  "audio/ogg",
	"opus": "audio/ogg",
	"aif":  "audio/aiff",
	"aiff": "audio/aiff",
	"wma":  "audio/x-ms-wma",
	"webm": "audio/webm",
}

// audioExts are the extensions of the types a browser names, for a file whose name says nothing.
var audioExts = map[string]string{
	"audio/mpeg":     "mp3",
	"audio/mp3":      "mp3",
	"audio/mp4":      "m4a",
	"audio/x-m4a":    "m4a",
	"audio/aac":      "aac",
	"audio/flac":     "flac",
	"audio/x-flac":   "flac",
	"audio/wav":      "wav",
	"audio/x-wav":    "wav",
	"audio/wave":     "wav",
	"audio/vnd.wave": "wav",
	"audio/ogg":      "ogg",
	"audio/opus":     "opus",
	"audio/aiff":     "aiff",
	"audio/x-aiff":   "aiff",
	"audio/webm":     "webm",
}

// anyAudio is the extension of a file that is audio of a kind not listed above; the worker finds out which.
const anyAudio = "audio"

// tuneExt is the extension a dropped file is kept under, one of this package's own whatever the name says; false
// for a file that is no audio, neither by its type nor by its name.
func tuneExt(name, contentType string) (string, bool) {
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))
	if _, ok := audioTypes[ext]; ok {
		return ext, true
	}
	media, _, err := mime.ParseMediaType(contentType)
	if err != nil || !strings.HasPrefix(media, "audio/") {
		return "", false
	}
	if ext, ok := audioExts[media]; ok {
		return ext, true
	}
	return anyAudio, true
}

// tuneType is the type the worker is told for a kept file.
func tuneType(file string) string {
	if t, ok := audioTypes[strings.TrimPrefix(filepath.Ext(file), ".")]; ok {
		return t
	}
	return "application/octet-stream"
}

// What the thread says when a tune could not be listened to: what happened, and what to do about it.
const (
	noteNoTunes   = "The Mac cannot listen to a tune yet, so the song goes on without it."
	noteTooLarge  = "That file is too large to listen to. A shorter one works."
	noteNoTune    = "I could not hear a melody to follow in that file. A song of up to six minutes works best."
	noteTuneError = "Listening to that file did not work. Drop it again to give it another try."
)

// TuneStore is what the listener needs of the database; *store.Store has it.
type TuneStore interface {
	AddItem(ctx context.Context, it store.Item) (store.Item, error)
	AddTune(ctx context.Context, t store.Tune) (store.Tune, error)
	Tune(ctx context.Context, id string) (store.Tune, error)
	ListeningTunes(ctx context.Context) ([]store.Tune, error)
	FinishTune(ctx context.Context, t store.Tune) error
	FailTune(ctx context.Context, id, errText string) error
	CancelTunes(ctx context.Context, songID, tuneID string) ([]store.Tune, error)
}

// TuneWorker writes a recording's melody down; *Client has it.
type TuneWorker interface {
	Tune(ctx context.Context, audio io.Reader, size int64, mime string) (workerapi.Tune, error)
}

// ListenerOptions is the listener's timing. A zero field takes its default.
type ListenerOptions struct {
	// RetryMin and RetryMax are as in Options; 2 s and 30 s.
	RetryMin time.Duration
	RetryMax time.Duration
	// TuneTimeout bounds listening to one tune, the sending of the file included; 20 min.
	TuneTimeout time.Duration
	// ExpectTimeout is how long an expected file may take to begin to arrive; 1 min.
	ExpectTimeout time.Duration
	// MaxTries is how often in a row a tune may fail for a reason that waiting for the Mac does not mend; 5.
	MaxTries int
}

func (o ListenerOptions) withDefaults() ListenerOptions {
	def := func(d *time.Duration, v time.Duration) {
		if *d <= 0 {
			*d = v
		}
	}
	def(&o.RetryMin, 2*time.Second)
	def(&o.RetryMax, 30*time.Second)
	def(&o.TuneTimeout, 20*time.Minute)
	def(&o.ExpectTimeout, time.Minute)
	if o.MaxTries <= 0 {
		o.MaxTries = 5
	}
	o.RetryMax = max(o.RetryMax, o.RetryMin)
	return o
}

// expected is a file announced for a song and not taken yet.
type expected struct {
	// over is closed once the file is taken, refused, or given up on.
	over chan struct{}
	// limit gives up on a file that does not begin to arrive.
	limit *time.Timer
	// cancelled says that the person goes on without the file: one still arriving is not taken. Guarded by the
	// listener's mu.
	cancelled bool
}

// Listener is an api.Listener whose Run loop has the worker listen to the dropped recordings, one at a time.
type Listener struct {
	st      TuneStore
	w       TuneWorker
	n       api.Notifier
	dataDir string
	log     *slog.Logger
	o       ListenerOptions
	// ended is called whenever a tune is no longer listened to: recordings may have waited for it.
	ended func()

	// wake holds at most one token: a tune was dropped since the loop last looked.
	wake chan struct{}

	// mu guards the fields below and is never held across a call to the worker, the database or the disk.
	mu sync.Mutex
	// current is the tune being listened to, interrupt what ends that now.
	current   string
	interrupt context.CancelFunc
	// expects are the files announced, by song.
	expects map[string]*expected
	// incoming are the ids of tunes whose file is being written and has no row yet.
	incoming map[string]bool
}

var _ api.Listener = (*Listener)(nil)

// NewListener returns a listener over st that has the melodies written down by w and keeps the files below dataDir
// meanwhile. ended is told whenever a tune is no longer listened to (Queue.Wake). Run works it off.
func NewListener(st TuneStore, w TuneWorker, n api.Notifier, ended func(), dataDir string, log *slog.Logger, o ListenerOptions) *Listener {
	return &Listener{st: st, w: w, n: n, ended: ended, dataDir: dataDir, log: log, o: o.withDefaults(),
		wake: make(chan struct{}, 1), expects: map[string]*expected{}, incoming: map[string]bool{}}
}

// Expect announces a file for the song.
func (l *Listener) Expect(songID string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.expects[songID] != nil {
		return
	}
	e := &expected{over: make(chan struct{})}
	e.limit = time.AfterFunc(l.o.ExpectTimeout, func() { l.settle(songID, e) })
	l.expects[songID] = e
}

// Expected reports whether a file is announced for the song and not taken yet.
func (l *Listener) Expected(songID string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.expects[songID] != nil
}

// Await waits until no file is expected for the song.
func (l *Listener) Await(ctx context.Context, songID string) error {
	l.mu.Lock()
	e := l.expects[songID]
	l.mu.Unlock()
	if e == nil {
		return nil
	}
	select {
	case <-e.over:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// arriving takes note that a file for the song begins to arrive: from here on its upload decides, not the limit.
func (l *Listener) arriving(songID string) *expected {
	l.mu.Lock()
	defer l.mu.Unlock()
	e := l.expects[songID]
	if e != nil {
		e.limit.Stop()
	}
	return e
}

// settle ends the waiting for an expected file, however it went. nil and one settled before are fine.
func (l *Listener) settle(songID string, e *expected) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if e == nil || l.expects[songID] != e {
		return
	}
	e.limit.Stop()
	delete(l.expects, songID)
	close(e.over)
}

// Listen keeps the dropped file and queues it. A song that does not exist is store.ErrNotFound.
func (l *Listener) Listen(ctx context.Context, songID, name string, file io.Reader, contentType string) (string, error) {
	// Settled when this returns: by then the row is there for a recording to wait for, or there will be none.
	e := l.arriving(songID)
	defer l.settle(songID, e)

	ext, ok := tuneExt(name, contentType)
	if !ok {
		return "", api.ErrNotAudio
	}
	id := store.NewID()
	l.mu.Lock()
	l.incoming[id] = true
	l.mu.Unlock()
	defer func() {
		l.mu.Lock()
		delete(l.incoming, id)
		l.mu.Unlock()
	}()
	path := api.TuneName(id, ext)
	if err := l.keep(path, file); err != nil {
		return "", err
	}
	l.mu.Lock()
	cancelled := e != nil && e.cancelled
	l.mu.Unlock()
	if cancelled {
		l.remove(path)
		return "", api.ErrDropCancelled
	}
	// The file is whole: a caller that leaves now has dropped it all the same.
	ctx = context.WithoutCancel(ctx)
	t, err := l.st.AddTune(ctx, store.Tune{ID: id, SongID: songID, Name: name, File: path})
	if err != nil {
		l.remove(path)
		return "", err
	}
	if _, err := l.st.AddItem(ctx, store.Item{SongID: songID, Kind: store.ItemTune, Ref: t.ID}); err != nil {
		// Without its card nobody would see the listening, or could cancel it.
		if ferr := l.st.FailTune(ctx, t.ID, "no card: "+err.Error()); ferr != nil && !errors.Is(ferr, store.ErrNotFound) {
			l.log.ErrorContext(ctx, "tune without a card left listening", "tune", t.ID, logging.Err(ferr))
		}
		l.remove(path)
		l.ended()
		return "", err
	}
	l.n.Changed(songID)
	select {
	case l.wake <- struct{}{}:
	default:
	}
	return t.ID, nil
}

// Cancel stops the listening to the song's tune of that id; an empty one means all of them and the file expected.
func (l *Listener) Cancel(ctx context.Context, songID, tuneID string) error {
	if tuneID == "" {
		l.mu.Lock()
		e := l.expects[songID]
		if e != nil {
			e.cancelled = true
		}
		l.mu.Unlock()
		l.settle(songID, e)
	}

	tunes, err := l.st.CancelTunes(ctx, songID, tuneID)
	if err != nil {
		return err
	}
	if len(tunes) == 0 {
		return nil
	}
	l.mu.Lock()
	for _, t := range tunes {
		if t.ID == l.current {
			l.interrupt()
		}
	}
	l.mu.Unlock()
	for _, t := range tunes {
		l.remove(t.File)
	}
	l.n.Changed(songID)
	l.ended()
	return nil
}

// Run works the tunes off, one at a time and the oldest first, until ctx ends. It then returns nil and leaves the
// tune it was listening to as it is: the next Run begins it again.
func (l *Listener) Run(ctx context.Context) error {
	retry := backoff{min: l.o.RetryMin, max: l.o.RetryMax}
	swept := false
	// tries counts, per tune, the failures in a row that waiting does not mend. In memory only, as the queue's.
	tries := map[string]int{}
	for ctx.Err() == nil {
		// Read before the rows: a file whose row is written in between has one by then, one still being written is
		// in incoming.
		var files []string
		if !swept {
			files = l.leftOver()
		}
		tunes, err := l.st.ListeningTunes(ctx)
		if err != nil {
			if ctx.Err() == nil {
				l.log.ErrorContext(ctx, "list the tunes to listen to", logging.Err(err))
				sleep(ctx, retry.next())
			}
			continue
		}
		if !swept {
			l.sweep(files, tunes)
			swept = true
		}
		if len(tunes) == 0 {
			retry.reset()
			select {
			case <-ctx.Done():
			case <-l.wake:
			}
			continue
		}
		if l.hear(ctx, tunes[0], tries) {
			retry.reset()
		} else {
			sleep(ctx, retry.next())
		}
	}
	return nil
}

// leftOver lists the kept files that are not being written right now, by the names a row would have.
func (l *Listener) leftOver() []string {
	entries, _ := os.ReadDir(filepath.Join(l.dataDir, tuneDir))
	l.mu.Lock()
	defer l.mu.Unlock()
	var names []string
	for _, e := range entries {
		if id, _, _ := strings.Cut(e.Name(), "."); !l.incoming[id] {
			names = append(names, tuneDir+"/"+e.Name())
		}
	}
	return names
}

// sweep removes the files no tune waits with: a crash left them, half-written or without their row.
func (l *Listener) sweep(files []string, tunes []store.Tune) {
	wanted := map[string]bool{}
	for _, t := range tunes {
		wanted[t.File] = true
	}
	for _, name := range files {
		if !wanted[name] {
			l.remove(name)
		}
	}
}

// hear has one tune listened to and stores what came of it; false when it is to be asked for again after a pause.
func (l *Listener) hear(ctx context.Context, t store.Tune, tries map[string]int) bool {
	// hctx ends early when the listening is cancelled, so the call to the worker does not sit it out.
	hctx, interrupt := context.WithCancel(ctx)
	defer interrupt()
	l.mu.Lock()
	l.current, l.interrupt = t.ID, interrupt
	l.mu.Unlock()
	defer func() {
		l.mu.Lock()
		l.current, l.interrupt = "", nil
		l.mu.Unlock()
	}()

	log := l.log.With("tune", t.ID)
	// A cancel between the list and the lines above found nobody to interrupt; it wrote its status first.
	switch cur, err := l.st.Tune(hctx, t.ID); {
	case hctx.Err() != nil:
		return true
	case errors.Is(err, store.ErrNotFound):
		l.remove(t.File) // the song was deleted
		return true
	case err != nil:
		log.ErrorContext(ctx, "read the tune", logging.Err(err))
		return false
	case cur.Status != store.TuneListening:
		return true
	}

	heard, timedOut, err := l.ask(hctx, t)
	if hctx.Err() != nil {
		// Cancelled, and whoever cancelled removed the file; or shutting down, and the next start asks again.
		return true
	}
	if err == nil && strings.TrimSpace(heard.Score) == "" {
		err = &StatusError{Code: workerapi.StatusNoTune, Message: "a tune without a score"}
	}
	if err != nil {
		if note := hopeless(err); note != "" {
			return l.fail(ctx, log, t, tries, err.Error(), note)
		}
		if away(err) && !undecodable(err) && !timedOut {
			log.InfoContext(ctx, "the worker is not ready to listen to a tune, asking again", logging.Err(err))
			return false
		}
		tries[t.ID]++
		if n := tries[t.ID]; n >= l.o.MaxTries {
			return l.fail(ctx, log, t, tries, gaveUp(n, err), noteTuneError)
		}
		log.WarnContext(ctx, "listening to the tune failed, asking again", "tries", tries[t.ID], logging.Err(err))
		return false
	}
	delete(tries, t.ID)

	t.Score, t.BPM, t.Keyscale, t.Beats, t.Seconds = heard.Score, heard.BPM, heard.Keyscale, heard.Beats, heard.Seconds
	// Minutes of listening are not thrown away for a shutdown that arrives now.
	if err := l.st.FinishTune(context.WithoutCancel(ctx), t); err != nil && !errors.Is(err, store.ErrNotFound) {
		log.ErrorContext(ctx, "store the tune", logging.Err(err))
		return false
	}
	// Not found is a tune cancelled or deleted with its song meanwhile: its file goes all the same.
	l.over(t)
	return true
}

// ask sends the tune's file to the worker; timedOut says the listening took longer than it may.
func (l *Listener) ask(ctx context.Context, t store.Tune) (heard workerapi.Tune, timedOut bool, err error) {
	f, err := os.Open(l.path(t.File))
	if err != nil {
		return workerapi.Tune{}, false, &localError{err}
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return workerapi.Tune{}, false, &localError{err}
	}
	cctx, cancel := context.WithTimeout(ctx, l.o.TuneTimeout)
	defer cancel()
	heard, err = l.w.Tune(cctx, f, info.Size(), tuneType(t.File))
	// An answer of the worker is never a listening that ran out of time, as in Queue.hear.
	var answered *StatusError
	timedOut = err != nil && errors.Is(cctx.Err(), context.DeadlineExceeded) && !errors.As(err, &answered)
	return heard, timedOut, err
}

// hopeless is what the thread says about an error no further try mends; empty for one that may pass.
func hopeless(err error) string {
	var se *StatusError
	switch {
	case errors.Is(err, os.ErrNotExist):
		return noteTuneError // the file is gone
	case !errors.As(err, &se):
		return ""
	case se.Code == workerapi.StatusNoTunes:
		return noteNoTunes
	case se.Code == workerapi.StatusTuneTooLarge:
		return noteTooLarge
	case se.Code == workerapi.StatusNoTune:
		return noteNoTune
	case se.Code == http.StatusBadRequest:
		return "" // the file broke off on the way
	case refused(err):
		return noteTuneError
	}
	return ""
}

// fail ends the listening without a tune: why goes to the log and the row, note into the thread. false when that
// could not be stored.
func (l *Listener) fail(ctx context.Context, log *slog.Logger, t store.Tune, tries map[string]int, why, note string) bool {
	log.WarnContext(ctx, "no tune heard", "reason", why)
	ctx = context.WithoutCancel(ctx)
	err := l.st.FailTune(ctx, t.ID, why)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		log.ErrorContext(ctx, "fail the tune", logging.Err(err))
		return false
	}
	delete(tries, t.ID)
	if err == nil {
		// Nobody is to be told about a tune cancelled meanwhile.
		if _, err := l.st.AddItem(ctx, store.Item{SongID: t.SongID, Kind: store.ItemNote, Text: note}); err != nil &&
			!errors.Is(err, store.ErrNotFound) {
			log.ErrorContext(ctx, "say why the tune failed", logging.Err(err))
		}
	}
	l.over(t)
	return true
}

// over follows the end of a tune's listening: the file has served, and recordings may have waited.
func (l *Listener) over(t store.Tune) {
	l.remove(t.File)
	l.n.Changed(t.SongID)
	l.ended()
}

// keep writes a dropped file below the data directory. It appears under its name only once it is whole. An error of
// the reader comes back as it is; a file without a byte is no audio.
func (l *Listener) keep(name string, src io.Reader) (err error) {
	path := l.path(name)
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, filepath.Base(path)+".*.part")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = f.Close()
			_ = os.Remove(f.Name())
		}
	}()
	n, err := io.Copy(f, src)
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("an empty file: %w", api.ErrNotAudio)
	}
	// Synced before the rename, or a power cut can leave the final name on empty blocks.
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func (l *Listener) path(name string) string {
	return filepath.Join(l.dataDir, filepath.FromSlash(name))
}

func (l *Listener) remove(name string) { _ = os.Remove(l.path(name)) }
