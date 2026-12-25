// Package cover makes the songs' pictures in the background: it asks the image service for one cover at a time,
// keeps the picture below the data directory and has it looked at once.
package cover

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/trick77/ship/kit/logging"

	"github.com/trick77/jamsession/backend/internal/api"
	"github.com/trick77/jamsession/backend/internal/store"
)

// MaxBytes is the largest picture kept. The image service sends a few MiB at most; anything far beyond that is not
// a cover, and the Pi holds every picture in memory once.
const MaxBytes = 20 << 20

// coverDir is where the pictures live, below the data directory. Stored names start with it.
const coverDir = "covers"

// Errors of Paint.
var (
	// ErrNoPrompt is a cover asked for without saying what to paint.
	ErrNoPrompt = errors.New("cover: a cover needs a prompt")
	// ErrNoPicture is an edit of a cover that has no picture (yet): there is nothing to edit.
	ErrNoPicture = errors.New("cover: the cover to edit has no picture")
)

// exts are the pictures taken, by mime, with the extension of their file. The picture is never decoded here, so
// the mime is all that says what the bytes are.
var exts = map[string]string{
	"image/jpeg": "jpg",
	"image/png":  "png",
	"image/webp": "webp",
}

// mimeOf is the mime of a stored picture, told from its name; empty for a name this package did not write.
func mimeOf(name string) string {
	ext := strings.TrimPrefix(filepath.Ext(name), ".")
	for mime, e := range exts {
		if e == ext {
			return mime
		}
	}
	return ""
}

// Store is what the painter needs of the database; *store.Store has it.
type Store interface {
	Song(ctx context.Context, id string) (store.Song, error)
	AddItem(ctx context.Context, it store.Item) (store.Item, error)
	AddCover(ctx context.Context, c store.Cover) (store.Cover, error)
	Cover(ctx context.Context, id string) (store.Cover, error)
	ClaimCover(ctx context.Context) (store.Cover, bool, error)
	RequeueCovers(ctx context.Context) error
	UpdateCover(ctx context.Context, c store.Cover) error
	CancelCovers(ctx context.Context, songID string) ([]store.Cover, error)
	UseCover(ctx context.Context, songID, coverID string) error
}

// Options is the painter's timing. A zero field takes its default.
type Options struct {
	// CallTimeout bounds one call to the image service; 3 min.
	CallTimeout time.Duration
	// LookTimeout bounds the look at a finished picture; 1 min.
	LookTimeout time.Duration
	// RetryPause is the pause before an image service that was not reached is asked a second time, and before the
	// database is asked again after it failed; 2 s.
	RetryPause time.Duration
}

func (o Options) withDefaults() Options {
	def := func(d *time.Duration, v time.Duration) {
		if *d <= 0 {
			*d = v
		}
	}
	def(&o.CallTimeout, 3*time.Minute)
	def(&o.LookTimeout, time.Minute)
	def(&o.RetryPause, 2*time.Second)
	return o
}

// Painter is the maker of covers: an api.Painter whose Run loop works the queued covers off, one at a time.
type Painter struct {
	st      Store
	img     api.Imager
	look    api.Looker
	n       api.Notifier
	dataDir string
	log     *slog.Logger
	o       Options

	// wake holds at most one token: a cover was queued since the loop last looked.
	wake chan struct{}

	// mu guards the two fields below and nothing else: it is never held across a call to the image service, the
	// looker or the database.
	mu sync.Mutex
	// current is the cover the loop works on, interrupt what ends its calls now.
	current   string
	interrupt context.CancelFunc
}

var _ api.Painter = (*Painter)(nil)

// New returns a painter over st that has its pictures made by img, looked at by look and kept below dataDir. Run
// works its queue off.
func New(st Store, img api.Imager, look api.Looker, n api.Notifier, dataDir string, log *slog.Logger, opts Options) *Painter {
	return &Painter{st: st, img: img, look: look, n: n, dataDir: dataDir, log: log, o: opts.withDefaults(),
		wake: make(chan struct{}, 1)}
}

// Paint queues a cover for the song and puts its card into the thread. A song or a cover to edit that does not
// exist, or a cover of another song, is store.ErrNotFound.
func (p *Painter) Paint(ctx context.Context, songID string, req api.CoverRequest) (string, error) {
	if strings.TrimSpace(req.Prompt) == "" {
		return "", ErrNoPrompt
	}
	if req.BaseID != "" {
		base, err := p.st.Cover(ctx, req.BaseID)
		if err != nil {
			return "", err
		}
		if base.SongID != songID {
			return "", store.ErrNotFound
		}
		if base.File == "" {
			return "", ErrNoPicture
		}
	}
	c, err := p.st.AddCover(ctx, store.Cover{SongID: songID, BaseID: req.BaseID, Summary: req.Summary,
		Prompt: req.Prompt, Lettering: req.Lettering})
	if err != nil {
		return "", err
	}
	if _, err := p.st.AddItem(ctx, store.Item{SongID: songID, Kind: store.ItemCover, Ref: c.ID}); err != nil {
		// Without its card nobody would see the cover, or could cancel it: it must not be painted, and paid for.
		c.Status, c.Error = store.CoverFailed, "no card: "+err.Error()
		if ferr := p.st.UpdateCover(context.WithoutCancel(ctx), c); ferr != nil && !errors.Is(ferr, store.ErrNotFound) {
			p.log.ErrorContext(ctx, "cover without a card left queued", "cover", c.ID, logging.Err(ferr))
		}
		return "", err
	}
	p.n.Changed(songID)
	select {
	case p.wake <- struct{}{}:
	default:
	}
	return c.ID, nil
}

// Cancel stops the song's queued covers and the one being painted, if it is the song's.
func (p *Painter) Cancel(ctx context.Context, songID string) error {
	covers, err := p.st.CancelCovers(ctx, songID)
	if err != nil {
		return err
	}
	if len(covers) == 0 {
		return nil
	}
	p.mu.Lock()
	for _, c := range covers {
		if c.ID == p.current {
			p.interrupt()
		}
	}
	p.mu.Unlock()
	p.n.Changed(songID)
	return nil
}

// Run works the queue off, one cover at a time and the oldest first, until ctx ends. It then returns nil and
// leaves a cover whose picture is still being made as running: the next Run queues it again.
func (p *Painter) Run(ctx context.Context) error {
	p.sweep()
	// Nothing outlives the process that asked for a picture, so what is marked running was lost with it.
	for {
		err := p.st.RequeueCovers(ctx)
		if err == nil {
			break
		}
		if ctx.Err() != nil {
			return nil //nolint:nilerr // shutting down is not a failure of the painter
		}
		p.log.ErrorContext(ctx, "requeue the covers a restart interrupted", logging.Err(err))
		if !sleep(ctx, p.o.RetryPause) {
			return nil
		}
	}
	for ctx.Err() == nil {
		c, ok, err := p.st.ClaimCover(ctx)
		switch {
		case ctx.Err() != nil:
		case err != nil:
			p.log.ErrorContext(ctx, "claim a cover", logging.Err(err))
			sleep(ctx, p.o.RetryPause)
		case ok:
			p.work(ctx, c)
		default:
			select {
			case <-ctx.Done():
			case <-p.wake:
			}
		}
	}
	return nil
}

// sweep removes pictures a crash left half-written.
func (p *Painter) sweep() {
	parts, _ := filepath.Glob(filepath.Join(p.dataDir, coverDir, "*.part"))
	for _, part := range parts {
		_ = os.Remove(part)
	}
}

// work takes one claimed cover to its end: done, failed, cancelled by somebody else, or ctx over.
func (p *Painter) work(ctx context.Context, c store.Cover) {
	// wctx ends early when the cover is cancelled, so the call to the image service does not sit it out.
	wctx, interrupt := context.WithCancel(ctx)
	defer interrupt()
	p.mu.Lock()
	p.current, p.interrupt = c.ID, interrupt
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		p.current, p.interrupt = "", nil
		p.mu.Unlock()
	}()

	log := p.log.With("cover", c.ID)
	// A cancel between the claim and the lines above found nobody to interrupt. It wrote its status before it
	// looked for the cover in work, so either this read sees it or the cancel saw the cover here: the picture of
	// a cancelled cover is never paid for unnoticed.
	switch cur, err := p.st.Cover(wctx, c.ID); {
	case errors.Is(err, store.ErrNotFound):
		return // the song was deleted
	case err != nil:
		if wctx.Err() != nil {
			return
		}
		// Painted all the same: a cancel missed here is still refused when the picture is stored.
		log.WarnContext(ctx, "read the claimed cover", logging.Err(err))
	case cur.Status != store.CoverRunning:
		return
	}
	p.n.Changed(c.SongID)

	req := api.ImageRequest{Prompt: c.Prompt, Lettering: c.Lettering != ""}
	if c.BaseID != "" {
		data, mime, err := p.base(wctx, c)
		if err != nil {
			if wctx.Err() == nil {
				p.fail(ctx, log, c, "the cover to edit: "+err.Error())
			}
			return
		}
		req.Base, req.BaseMime = data, mime
	}

	img, err := p.make(wctx, log, req)
	if wctx.Err() != nil {
		// Cancelled, and whatever arrived is thrown away; or shutting down, and the cover stays running for the
		// next start.
		return
	}
	if err != nil {
		log.WarnContext(ctx, "cover failed", logging.Err(err))
		p.fail(ctx, log, c, err.Error())
		return
	}
	ext, ok := exts[img.Mime]
	switch {
	case !ok:
		err = fmt.Errorf("the image service sent %q, not a jpeg, png or webp", img.Mime)
	case len(img.Data) == 0:
		err = errors.New("the image service sent an empty picture")
	case len(img.Data) > MaxBytes:
		err = fmt.Errorf("the image service sent %d bytes, more than the %d kept", len(img.Data), MaxBytes)
	}
	if err != nil {
		log.WarnContext(ctx, "cover failed", logging.Err(err))
		p.fail(ctx, log, c, err.Error())
		return
	}
	name := api.CoverName(c.ID, ext)
	if err := p.write(name, img.Data); err != nil {
		log.ErrorContext(ctx, "write the cover", logging.Err(err))
		p.fail(ctx, log, c, "write the picture: "+err.Error())
		return
	}

	read, hue := p.lookAt(wctx, log, c, img)

	// The file is in place and paid for: a cancel or a shutdown arriving now must not leave it without the row
	// that names it, for nothing would ever remove it. A cancelled cover is refused by the store itself.
	sctx := context.WithoutCancel(ctx)
	c.Status, c.File, c.Model, c.CostNanoUSD, c.Read, c.Hue, c.Error = store.CoverDone, name, img.Model, img.CostNanoUSD, read, hue, ""
	if err := p.st.UpdateCover(sctx, c); err != nil {
		// Cancelled or deleted with its song meanwhile, or the database failed: no row names the file.
		p.remove(name)
		if !errors.Is(err, store.ErrNotFound) {
			log.ErrorContext(ctx, "store the finished cover", logging.Err(err))
		}
		return
	}
	if err := p.use(sctx, c); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			// The song was deleted after the update: its files were listed before this one had a name.
			p.remove(name)
			return
		}
		log.ErrorContext(ctx, "make the cover the song's", logging.Err(err))
	}
	p.n.Changed(c.SongID)
}

// base reads the picture an edit starts from.
func (p *Painter) base(ctx context.Context, c store.Cover) (data []byte, mime string, err error) {
	base, err := p.st.Cover(ctx, c.BaseID)
	if err != nil {
		return nil, "", err
	}
	mime = mimeOf(base.File)
	if base.SongID != c.SongID || mime == "" || !filepath.IsLocal(filepath.FromSlash(base.File)) {
		return nil, "", ErrNoPicture
	}
	data, err = os.ReadFile(filepath.Join(p.dataDir, filepath.FromSlash(base.File)))
	if err != nil {
		return nil, "", err
	}
	return data, mime, nil
}

// make asks the image service for the picture, a second time when the first failed in a way that is safe to
// repeat.
func (p *Painter) make(ctx context.Context, log *slog.Logger, req api.ImageRequest) (api.Image, error) {
	for try := 1; ; try++ {
		cctx, cancel := context.WithTimeout(ctx, p.o.CallTimeout)
		img, err := p.img.Make(cctx, req)
		cancel()
		if err == nil || ctx.Err() != nil || try > 1 || !retryable(err) {
			return img, err
		}
		log.InfoContext(ctx, "the image service was not reached, asking once more", logging.Err(err))
		if !sleep(ctx, p.o.RetryPause) {
			return api.Image{}, ctx.Err()
		}
	}
}

// retryable reports whether the image service may be asked again after err. Only the imager knows whether its
// request was taken, and a request once taken may be painted and billed whatever happened to the call (it ran out
// of time, the connection broke, the picture could not be fetched): a second one would pay twice. So an error
// counts only when it says itself, by a Retryable method in its chain, that nothing was taken.
func retryable(err error) bool {
	var r interface{ Retryable() bool }
	return errors.As(err, &r) && r.Retryable()
}

// write puts the picture below the data directory. The file appears under its name only once it is whole: it is
// written beside it and renamed.
func (p *Painter) write(name string, data []byte) (err error) {
	path := filepath.Join(p.dataDir, filepath.FromSlash(name))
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
	if _, err := f.Write(data); err != nil {
		return err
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

func (p *Painter) remove(name string) {
	_ = os.Remove(filepath.Join(p.dataDir, filepath.FromSlash(name)))
}

// lookAt has the finished picture looked at: what is written on it, and its main colour. A look that fails costs
// the cover neither: it reads as nothing written and no colour.
func (p *Painter) lookAt(ctx context.Context, log *slog.Logger, c store.Cover, img api.Image) (read string, hue int) {
	lctx, cancel := context.WithTimeout(ctx, p.o.LookTimeout)
	defer cancel()
	read, hue, err := p.look.Look(lctx, c.SongID, img.Data, img.Mime, c.Lettering)
	if err != nil {
		if ctx.Err() == nil {
			log.WarnContext(ctx, "the cover was not looked at", logging.Err(err))
		}
		return "", -1
	}
	if hue < 0 || hue > 359 {
		log.WarnContext(ctx, "the look found no colour", "hue", hue)
		hue = -1
	}
	return read, hue
}

// use makes the finished cover the song's when the song has none, or when the cover it was edited from is the
// current one: then the edit is what the user asked the current picture to become.
func (p *Painter) use(ctx context.Context, c store.Cover) error {
	song, err := p.st.Song(ctx, c.SongID)
	if err != nil {
		return err
	}
	if song.CoverID != "" && (c.BaseID == "" || song.CoverID != c.BaseID) {
		return nil
	}
	return p.st.UseCover(ctx, c.SongID, c.ID)
}

// fail ends the cover as failed. The reason is for the log, never shown.
func (p *Painter) fail(ctx context.Context, log *slog.Logger, c store.Cover, reason string) {
	c.Status, c.Error = store.CoverFailed, reason
	if err := p.st.UpdateCover(ctx, c); err != nil {
		// Not found: cancelled or deleted meanwhile, and nobody waits for the failure.
		if !errors.Is(err, store.ErrNotFound) && ctx.Err() == nil {
			log.ErrorContext(ctx, "fail the cover", logging.Err(err))
		}
		return
	}
	p.n.Changed(c.SongID)
}

// sleep waits d or until ctx ends; false when ctx ended.
func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
