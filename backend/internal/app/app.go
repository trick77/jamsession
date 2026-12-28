// Package app is jamsession's HTTP API: the routes listed in package api, over the store, the conversation and the
// recording queue.
package app

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/trick77/ship/kit/httpx"
	"github.com/trick77/ship/kit/logging"
	"github.com/trick77/ship/kit/sse"

	"github.com/trick77/jamsession/backend/internal/api"
	"github.com/trick77/jamsession/backend/internal/store"
	"github.com/trick77/jamsession/backend/internal/tags"
)

// maxBody caps a request body: a message is a few lines of text and a handful of marks.
const maxBody = 64 << 10

// heartbeat keeps an event stream that has nothing to say open through proxies, and is how a stream learns that
// its reader left.
const heartbeat = 25 * time.Second

// EventChanged is the event a song's stream sends when its thread should be read again.
const EventChanged = "changed"

// Store is what the API needs of the database; *store.Store has it.
type Store interface {
	Ping(ctx context.Context) error
	Songs(ctx context.Context) ([]store.Song, error)
	CreateSong(ctx context.Context, artist string) (store.Song, error)
	Song(ctx context.Context, id string) (store.Song, error)
	DeleteSong(ctx context.Context, id string) error
	Thread(ctx context.Context, songID string) (store.Thread, error)
	AudioFiles(ctx context.Context, songID string) ([]string, error)
	SetTitle(ctx context.Context, songID, title string) error
	UseLyrics(ctx context.Context, songID, lyricsID string) error
	UseStyle(ctx context.Context, songID, styleID string) error
	UseTake(ctx context.Context, songID, takeID string) error
	Take(ctx context.Context, id string) (store.Take, error)
	RateTake(ctx context.Context, takeID string, rating int) error
	Recording(ctx context.Context, id string) (store.Recording, error)
	Lyrics(ctx context.Context, id string) (store.Lyrics, error)
	Style(ctx context.Context, id string) (store.Style, error)
	Cover(ctx context.Context, id string) (store.Cover, error)
	UseCover(ctx context.Context, songID, coverID string) error
	CoverFiles(ctx context.Context, songID string) ([]string, error)
	Tune(ctx context.Context, id string) (store.Tune, error)
	TuneFiles(ctx context.Context, songID string) ([]string, error)
	SetTuneOctaves(ctx context.Context, songID, tuneID string, octaves int) error
	UseTune(ctx context.Context, songID, tuneID string) error
	UseNoTune(ctx context.Context, songID string) error
	Artists(ctx context.Context) ([]store.Artist, error)
	Artist(ctx context.Context, id string) (store.Artist, error)
	ArtistPage(ctx context.Context, id string) (store.ArtistPage, error)
	Sheet(ctx context.Context, id string) (store.Sheet, error)
	Sheets(ctx context.Context) ([]store.Sheet, error)
	SavedSheets(ctx context.Context) ([]store.Sheet, error)
	SaveSheet(ctx context.Context, id string, saved bool) error
	DeleteSheet(ctx context.Context, id string) error
}

// References reads a reference up on the web; *chat.Chat is one.
type References interface {
	// ReadUp answers when the reference is written again from the pages a search found. api.ErrNoSearch and
	// api.ErrNothingFound leave it as it was.
	ReadUp(ctx context.Context, sheetID string) (store.Sheet, error)
}

// Events is the change notifier and the way to listen to one song; *events.Hub has it.
type Events interface {
	api.Notifier
	// Subscribe opens a subscription to one song: ch receives after its changes and is closed by cancel or when
	// the hub shuts down; ok false means no subscription was opened.
	Subscribe(songID string) (ch <-chan struct{}, cancel func(), ok bool)
}

// Tagger copies an MP3 from src to dst with t as its tag; tags.Write is one.
type Tagger func(dst io.Writer, src io.Reader, t tags.Tags) error

// App serves the API.
type App struct {
	Store    Store
	Talker   api.Talker
	Recorder api.Recorder
	// Listener listens to dropped tunes.
	Listener api.Listener
	// Painter makes the covers; nil where no image service is set up: there is then nothing to stop.
	Painter api.Painter
	// Artists rewrites profiles; nil where no writing model is set up: a change is then refused.
	Artists api.Artists
	// Ideas suggests what a new song could be about, for the start page.
	Ideas api.Ideas
	// References reads references up; nil where there is no conversation to do it: reading up is then refused.
	References References
	Events     Events
	// DataDir is the directory the stored file names (audio, covers) are relative to.
	DataDir string
	// Tag writes the tag of a downloaded take.
	Tag Tagger
	Log *slog.Logger
}

// Handler is the API under /api, kit's probes, and static (the embedded UI) for everything else.
func (a *App) Handler(static http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/", static)
	httpx.Health(mux, a.Log, httpx.Check{Name: "store", Run: a.Store.Ping})
	mux.HandleFunc("GET /api/songs", a.songs)
	mux.HandleFunc("POST /api/songs", a.newSong)
	mux.HandleFunc("GET /api/songs/{id}", a.thread)
	mux.HandleFunc("DELETE /api/songs/{id}", a.deleteSong)
	mux.HandleFunc("POST /api/songs/{id}/messages", a.say)
	mux.HandleFunc("POST /api/songs/{id}/use", a.use)
	mux.HandleFunc("POST /api/songs/{id}/tune", a.dropTune)
	mux.HandleFunc("POST /api/songs/{id}/tune/octaves", a.moveTune)
	mux.HandleFunc("POST /api/songs/{id}/cancel", a.cancel)
	mux.HandleFunc("GET /api/songs/{id}/events", a.events)
	mux.HandleFunc("POST /api/takes/{id}/rating", a.rate)
	mux.HandleFunc("GET /api/takes/{id}/audio", a.audio)
	mux.HandleFunc("GET /api/takes/{id}/download", a.download)
	mux.HandleFunc("GET /api/covers/{id}/image", a.coverImage)
	mux.HandleFunc("GET /api/artists", a.artists)
	mux.HandleFunc("GET /api/artists/{id}", a.artistPage)
	mux.HandleFunc("POST /api/artists/{id}/change", a.changeArtist)
	mux.HandleFunc("GET /api/sheets", a.sheets)
	mux.HandleFunc("POST /api/sheets/{id}/save", a.saveSheet)
	mux.HandleFunc("POST /api/sheets/{id}/readup", a.readUpSheet)
	mux.HandleFunc("DELETE /api/sheets/{id}", a.deleteSheet)
	mux.HandleFunc("GET /api/status", a.status)
	mux.HandleFunc("GET /api/ideas", a.ideas)
	// An unknown API path, or a known one with another method, is JSON too, never the UI's shell.
	mux.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) {
		httpx.WriteError(w, http.StatusNotFound, "not found")
	})
	return mux
}

// failed answers a store error: 404 for a row that is not there, 500 with a fixed phrase for anything else. The
// cause goes to the log only.
func failed(w http.ResponseWriter, r *http.Request, err error, msg string) {
	if errors.Is(err, store.ErrNotFound) {
		httpx.WriteError(w, http.StatusNotFound, "not found")
		return
	}
	httpx.ServerError(w, r, err, msg)
}

// song is the song the route names; false when it answered instead (unknown, or the store failed).
func (a *App) song(w http.ResponseWriter, r *http.Request) (store.Song, bool) {
	song, err := a.Store.Song(r.Context(), r.PathValue("id"))
	if err != nil {
		failed(w, r, err, "could not read the song")
		return store.Song{}, false
	}
	return song, true
}

func (a *App) songs(w http.ResponseWriter, r *http.Request) {
	songs, err := a.Store.Songs(r.Context())
	if err != nil {
		httpx.ServerError(w, r, err, "could not read the songs")
		return
	}
	httpx.WriteJSON(w, http.StatusOK, songs)
}

func (a *App) newSong(w http.ResponseWriter, r *http.Request) {
	var in api.NewSong
	if !httpx.DecodeJSON(w, r, &in, maxBody) {
		return
	}
	if strings.TrimSpace(in.Text) == "" {
		httpx.WriteError(w, http.StatusBadRequest, "text is required")
		return
	}
	song, err := a.Store.CreateSong(r.Context(), in.Artist)
	if err != nil {
		httpx.ServerError(w, r, err, "could not create the song")
		return
	}
	// Before the conversation starts: its first recording must already find the file expected.
	if in.Tune {
		a.Listener.Expect(song.ID)
	}
	if err := a.Talker.Say(r.Context(), song.ID, api.Message{Text: in.Text}); err != nil {
		if in.Tune {
			if lerr := a.Listener.Cancel(context.WithoutCancel(r.Context()), song.ID, ""); lerr != nil {
				a.Log.ErrorContext(r.Context(), "stop expecting a tune", "song", song.ID, logging.Err(lerr))
			}
		}
		// A song whose first message was not taken is an empty page nobody asked for.
		if derr := a.Store.DeleteSong(context.WithoutCancel(r.Context()), song.ID); derr != nil {
			a.Log.ErrorContext(r.Context(), "remove the song whose first message failed", "song", song.ID, logging.Err(derr))
		}
		httpx.ServerError(w, r, err, "could not start the conversation")
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, song)
}

func (a *App) thread(w http.ResponseWriter, r *http.Request) {
	th, err := a.Store.Thread(r.Context(), r.PathValue("id"))
	if err != nil {
		failed(w, r, err, "could not read the song")
		return
	}
	// Not stored: an answer in the making lives in the conversation, and ends with the process.
	th.Answering = a.Talker.Answering(th.Song.ID)
	httpx.WriteJSON(w, http.StatusOK, th)
}

func (a *App) deleteSong(w http.ResponseWriter, r *http.Request) {
	song, ok := a.song(w, r)
	if !ok {
		return
	}
	// Once begun, a delete is seen through even if the client leaves: half of it is a song without its files.
	ctx := context.WithoutCancel(r.Context())
	// The answer first, and it has ended when Cancel returns: a turn still running could queue a recording after
	// the recordings were stopped, for a song that is about to go.
	a.Talker.Cancel(song.ID)
	if err := a.Recorder.Cancel(ctx, song.ID); err != nil {
		httpx.ServerError(w, r, err, "could not stop the song's recordings")
		return
	}
	// After the recordings: one that waited for a tune would start when its listening is cancelled.
	if err := a.Listener.Cancel(ctx, song.ID, ""); err != nil {
		httpx.ServerError(w, r, err, "could not stop listening to the song's tunes")
		return
	}
	// A picture still being made would be paid for and written for a song that is gone.
	if a.Painter != nil {
		if err := a.Painter.Cancel(ctx, song.ID); err != nil {
			httpx.ServerError(w, r, err, "could not stop the song's covers")
			return
		}
	}
	// Listed before the rows go: afterwards nothing names the files.
	files, err := a.Store.AudioFiles(ctx, song.ID)
	if err != nil {
		httpx.ServerError(w, r, err, "could not delete the song")
		return
	}
	pictures, err := a.Store.CoverFiles(ctx, song.ID)
	if err != nil {
		httpx.ServerError(w, r, err, "could not delete the song")
		return
	}
	files = append(files, pictures...)
	// None but one dropped since the listening was cancelled.
	dropped, err := a.Store.TuneFiles(ctx, song.ID)
	if err != nil {
		httpx.ServerError(w, r, err, "could not delete the song")
		return
	}
	files = append(files, dropped...)
	// A take fetched in this very moment has its file but not yet its name in the row: every take's file is
	// removed by the name the queue gives it, stored or not.
	th, err := a.Store.Thread(ctx, song.ID)
	if err != nil {
		failed(w, r, err, "could not delete the song")
		return
	}
	for _, rec := range th.Recordings {
		for _, t := range rec.Takes {
			if name := api.AudioName(t.ID); !slices.Contains(files, name) {
				files = append(files, name)
			}
		}
	}
	// The same for a cover, whose row does not say which kind of picture was written: every name it could have.
	for _, c := range th.Covers {
		for _, ext := range coverExts {
			if name := api.CoverName(c.ID, ext); !slices.Contains(files, name) {
				files = append(files, name)
			}
		}
	}
	if err := a.Store.DeleteSong(ctx, song.ID); err != nil {
		failed(w, r, err, "could not delete the song")
		return
	}
	a.removeFiles(ctx, files)
	// A page still open on the song reads again and finds it gone.
	a.Events.Changed(song.ID)
	w.WriteHeader(http.StatusNoContent)
}

// removeFiles deletes a song's audio, pictures and dropped recordings. A file that stays is logged, not an error:
// the song is gone either way.
func (a *App) removeFiles(ctx context.Context, files []string) {
	if len(files) == 0 {
		return
	}
	root, err := os.OpenRoot(a.DataDir)
	if err != nil {
		a.Log.ErrorContext(ctx, "open the data directory", logging.Err(err))
		return
	}
	defer func() { _ = root.Close() }()
	for _, name := range files {
		// The root refuses a stored name that points outside the data directory.
		if err := root.Remove(filepath.FromSlash(name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			a.Log.WarnContext(ctx, "file not removed", "file", name, logging.Err(err))
		}
	}
}

func (a *App) say(w http.ResponseWriter, r *http.Request) {
	var in api.Message
	if !httpx.DecodeJSON(w, r, &in, maxBody) {
		return
	}
	// The conversation takes no message without words: marks alone say where, not what.
	if strings.TrimSpace(in.Text) == "" {
		httpx.WriteError(w, http.StatusBadRequest, "text is required")
		return
	}
	for _, m := range in.Marks {
		if (m.Kind != api.MarkLine && m.Kind != api.MarkMoment) || m.Ref == "" {
			httpx.WriteError(w, http.StatusBadRequest, "a mark needs a kind (line, moment) and a ref")
			return
		}
	}
	song, ok := a.song(w, r)
	if !ok {
		return
	}
	if err := a.Talker.Say(r.Context(), song.ID, in); err != nil {
		failed(w, r, err, "could not take the message")
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (a *App) use(w http.ResponseWriter, r *http.Request) {
	var in api.Use
	if !httpx.DecodeJSON(w, r, &in, maxBody) {
		return
	}
	set := 0
	for _, v := range []string{in.LyricsID, in.StyleID, in.TakeID, in.CoverID, in.TuneID, in.Title} {
		if v != "" {
			set++
		}
	}
	if in.NoTune {
		set++
	}
	if set != 1 || (in.Title != "" && strings.TrimSpace(in.Title) == "") {
		httpx.WriteError(w, http.StatusBadRequest,
			"exactly one of lyricsId, styleId, takeId, coverId, tuneId, noTune, title is required")
		return
	}
	ctx, id := r.Context(), r.PathValue("id")
	var err error
	switch {
	case in.LyricsID != "":
		err = a.Store.UseLyrics(ctx, id, in.LyricsID)
	case in.StyleID != "":
		err = a.Store.UseStyle(ctx, id, in.StyleID)
	case in.TakeID != "":
		err = a.Store.UseTake(ctx, id, in.TakeID)
	case in.CoverID != "":
		err = a.Store.UseCover(ctx, id, in.CoverID)
	case in.TuneID != "":
		err = a.Store.UseTune(ctx, id, in.TuneID)
	case in.NoTune:
		err = a.Store.UseNoTune(ctx, id)
	default:
		err = a.Store.SetTitle(ctx, id, in.Title)
	}
	if err != nil {
		// Also a version of another song: not this song's to use.
		failed(w, r, err, "could not change the song")
		return
	}
	a.Events.Changed(id)
	song, ok := a.song(w, r)
	if !ok {
		return
	}
	httpx.WriteJSON(w, http.StatusOK, song)
}

// cancel stops one thing, the one the request names: the button that stops an answer must not take a recording of
// several minutes with it, nor the other way round.
func (a *App) cancel(w http.ResponseWriter, r *http.Request) {
	var in api.Cancel
	if !httpx.DecodeJSON(w, r, &in, maxBody) {
		return
	}
	switch in.What {
	case api.CancelAnswer, api.CancelRecording, api.CancelCover, api.CancelTune:
	default:
		httpx.WriteError(w, http.StatusBadRequest, "what is answer, recording, cover or tune")
		return
	}
	if in.TuneID != "" && in.What != api.CancelTune {
		httpx.WriteError(w, http.StatusBadRequest, "tuneId goes with tune only")
		return
	}
	song, ok := a.song(w, r)
	if !ok {
		return
	}
	// A stop once asked for is seen through even if the client leaves.
	ctx := context.WithoutCancel(r.Context())
	switch in.What {
	case api.CancelAnswer:
		a.Talker.Cancel(song.ID)
	case api.CancelRecording:
		if err := a.Recorder.Cancel(ctx, song.ID); err != nil {
			httpx.ServerError(w, r, err, "could not stop the song's recordings")
			return
		}
	case api.CancelTune:
		if err := a.Listener.Cancel(ctx, song.ID, in.TuneID); err != nil {
			httpx.ServerError(w, r, err, "could not stop listening to the song's tunes")
			return
		}
	default:
		// Without a painter no cover is being made: nothing to stop is a stop that worked.
		if a.Painter == nil {
			break
		}
		if err := a.Painter.Cancel(ctx, song.ID); err != nil {
			httpx.ServerError(w, r, err, "could not stop the song's covers")
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *App) events(w http.ResponseWriter, r *http.Request) {
	song, ok := a.song(w, r)
	if !ok {
		return
	}
	ch, stop, ok := a.Events.Subscribe(song.ID)
	if !ok {
		// Shutting down: the page's EventSource tries again by itself.
		httpx.SetRetryAfter(w, 5*time.Second)
		httpx.WriteError(w, http.StatusServiceUnavailable, "not now")
		return
	}
	defer stop()
	stream, err := sse.Open(w)
	if err != nil {
		if errors.Is(err, sse.ErrNoFlush) {
			httpx.ServerError(w, r, err, "could not open the stream")
		}
		return
	}
	defer stream.Close()
	stream.Heartbeat(heartbeat)
	for {
		select {
		case <-r.Context().Done():
			return
		case <-stream.Done():
			return
		case _, open := <-ch:
			if !open {
				return
			}
			// The data is never read; a field that is not empty makes every client dispatch the event.
			if stream.Send(EventChanged, song.ID) != nil {
				return
			}
		}
	}
}

func (a *App) rate(w http.ResponseWriter, r *http.Request) {
	var in api.Rating
	if !httpx.DecodeJSON(w, r, &in, maxBody) {
		return
	}
	if in.Rating < -1 || in.Rating > 1 {
		httpx.WriteError(w, http.StatusBadRequest, "rating is -1, 0 or 1")
		return
	}
	take, err := a.Store.Take(r.Context(), r.PathValue("id"))
	if err == nil {
		err = a.Store.RateTake(r.Context(), take.ID, in.Rating)
	}
	if err != nil {
		failed(w, r, err, "could not rate the take")
		return
	}
	a.Events.Changed(take.SongID)
	w.WriteHeader(http.StatusNoContent)
}

// open opens a stored file (audio, picture) for reading. Below the data directory and nowhere else: a stored name
// with ".." or a symlink out of it is refused by the root, whatever put it into the database.
func (a *App) open(name string) (*os.File, error) {
	f, err := os.OpenInRoot(a.DataDir, filepath.FromSlash(name))
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = errors.New("not a regular file")
	}
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

// takeAudio opens the audio of the take the route names; false when it answered instead. No audio yet is 404.
func (a *App) takeAudio(w http.ResponseWriter, r *http.Request) (store.Take, *os.File, bool) {
	take, err := a.Store.Take(r.Context(), r.PathValue("id"))
	if err != nil {
		failed(w, r, err, "could not read the take")
		return store.Take{}, nil, false
	}
	if take.Audio == "" {
		httpx.WriteError(w, http.StatusNotFound, "no audio yet")
		return store.Take{}, nil, false
	}
	f, err := a.open(take.Audio)
	if err != nil {
		a.Log.WarnContext(r.Context(), "audio file not opened", "take", take.ID, logging.Err(err))
		httpx.WriteError(w, http.StatusNotFound, "no audio")
		return store.Take{}, nil, false
	}
	return take, f, true
}

func (a *App) audio(w http.ResponseWriter, r *http.Request) {
	_, f, ok := a.takeAudio(w, r)
	if !ok {
		return
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		httpx.ServerError(w, r, err, "could not read the audio")
		return
	}
	w.Header().Set("Content-Type", "audio/mpeg")
	// A take's file never changes once it is there.
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	http.ServeContent(w, r, "", info.ModTime(), f)
}

func (a *App) download(w http.ResponseWriter, r *http.Request) {
	take, f, ok := a.takeAudio(w, r)
	if !ok {
		return
	}
	defer func() { _ = f.Close() }()
	ctx := r.Context()
	song, err := a.Store.Song(ctx, take.SongID)
	if err != nil {
		failed(w, r, err, "could not read the song")
		return
	}
	t := tags.Tags{Title: song.Title, Artist: song.Artist, Album: song.Album, Track: song.Track}
	t.Cover, t.CoverMIME = a.coverPicture(ctx, song)
	rec, err := a.Store.Recording(ctx, take.RecordingID)
	if err != nil {
		failed(w, r, err, "could not read the recording")
		return
	}
	// The sound this take was recorded in, not the song's current one.
	style, err := a.Store.Style(ctx, rec.StyleID)
	if err != nil {
		failed(w, r, err, "could not read the style")
		return
	}
	t.Genre, t.Year, t.Millis = genreOf(style), take.CreatedAt.Year(), int64(math.Round(take.Seconds*1000))
	t.BPM, t.Key = tempoAndKey(take.Plan, style)
	// The words this take sings, not the song's current ones. An instrumental has none.
	if rec.LyricsID != "" {
		lyrics, err := a.Store.Lyrics(ctx, rec.LyricsID)
		if err != nil {
			failed(w, r, err, "could not read the lyrics")
			return
		}
		t.Lyrics, t.Language = plainLyrics(lyrics.Body), language3(lyrics.Language)
	}
	// Where the take was listened to, the lines it sings carry their times.
	t.Synced = timedLyrics(take.Lines)
	// Tagged into memory first (a take is some megabytes): a tagger that fails halfway must not have sent half a
	// file under a 200.
	var buf bytes.Buffer
	if err := a.Tag(&buf, f, t); err != nil {
		httpx.ServerError(w, r, err, "could not prepare the download")
		return
	}
	w.Header().Set("Content-Type", "audio/mpeg")
	w.Header().Set("Content-Disposition", attachment(fileName(song.Artist, song.Title)))
	// The tag follows the song's title, artist, album and cover, which may change.
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(buf.Bytes()))
}

func (a *App) status(w http.ResponseWriter, r *http.Request) {
	httpx.WriteJSON(w, http.StatusOK, a.Recorder.Status(r.Context()))
}

// ideas answers with the newest ideas at once, or with after={seq} once there are newer ones than that set.
func (a *App) ideas(w http.ResponseWriter, r *http.Request) {
	// Reading the ideas can have new ones written, which costs a model call: not for another site's page that a
	// LAN user has open (an <img> is enough for a GET). A browser says where a request comes from.
	if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		httpx.WriteError(w, http.StatusForbidden, "not from another site")
		return
	}
	var set api.IdeaSet
	var err error
	if raw := r.URL.Query().Get("after"); raw != "" {
		seq, perr := strconv.ParseInt(raw, 10, 64)
		if perr != nil || seq < 0 {
			httpx.WriteError(w, http.StatusBadRequest, "after is the seq of a set")
			return
		}
		set, err = a.Ideas.After(r.Context(), seq)
	} else {
		set, err = a.Ideas.Current(r.Context())
	}
	if err != nil {
		// The page that waited has gone: nobody reads an answer.
		if r.Context().Err() != nil {
			return
		}
		httpx.ServerError(w, r, err, "could not read the ideas")
		return
	}
	// Never from a cache: the same address answers with newer ideas later.
	w.Header().Set("Cache-Control", "no-store")
	httpx.WriteJSON(w, http.StatusOK, set)
}
