// Package chat is the conversation of a song: it takes what the user says, lets a language model decide what to
// do about it, does that through the studio and the recording queue, and writes the result into the thread.
//
// Nothing of the model's own messages is kept. Every turn is rebuilt from the thread, so the thread is the only
// truth and a restart loses no context.
package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"

	"github.com/trick77/toolkit/llmwire"

	"github.com/trick77/jamsession/backend/internal/api"
	"github.com/trick77/jamsession/backend/internal/store"
	"github.com/trick77/jamsession/backend/internal/studio"
)

// Store is what the conversation needs of the database. *store.Store is one.
type Store interface {
	Song(ctx context.Context, id string) (store.Song, error)
	Songs(ctx context.Context) ([]store.Song, error)
	Artists(ctx context.Context) ([]store.Artist, error)
	Artist(ctx context.Context, id string) (store.Artist, error)
	Albums(ctx context.Context, artistID string) ([]store.Album, error)
	SetAlbum(ctx context.Context, songID, title string) error
	AddSheet(ctx context.Context, sh store.Sheet) (store.Sheet, error)
	Sheet(ctx context.Context, id string) (store.Sheet, error)
	Sheets(ctx context.Context) ([]store.Sheet, error)
	FindSheet(ctx context.Context, key string) (store.Sheet, bool, error)
	AddSheetAlias(ctx context.Context, id, key string) error
	UseSheet(ctx context.Context, id string) error
	RewriteSheet(ctx context.Context, sh store.Sheet) error
	RenameSheet(ctx context.Context, id, name string) error
	SetSheetLyrics(ctx context.Context, id, lyrics, language, source string) error
	Thread(ctx context.Context, songID string) (store.Thread, error)
	AddItem(ctx context.Context, it store.Item) (store.Item, error)
	AddLyrics(ctx context.Context, songID, body, language string) (store.Lyrics, error)
	AddLyricsFrom(ctx context.Context, songID, baseID, body, language string) (store.Lyrics, error)
	AddStyle(ctx context.Context, st store.Style) (store.Style, error)
	UseLyrics(ctx context.Context, songID, lyricsID string) error
	UseStyle(ctx context.Context, songID, styleID string) error
	UseTune(ctx context.Context, songID, tuneID string) error
	UseNoTune(ctx context.Context, songID string) error
	SetTuneOctaves(ctx context.Context, songID, tuneID string, octaves int) error
	SetTitle(ctx context.Context, songID, title string) error
	SetArtist(ctx context.Context, songID, artist string) error
	AddExclusion(ctx context.Context, songID, text string) (store.Exclusion, error)
	RemoveExclusion(ctx context.Context, id string) error
	AddRun(ctx context.Context, r store.Run) error
}

// Studio writes lyrics, styles, names, style sheets and what a cover shows. *studio.Studio is one.
type Studio interface {
	Draft(ctx context.Context, req studio.DraftRequest) (studio.Draft, error)
	RewriteLyrics(ctx context.Context, req studio.LyricsRequest) (studio.Lyrics, error)
	ChangeStyle(ctx context.Context, req studio.StyleRequest) (store.Style, error)
	SuggestNames(ctx context.Context, req studio.NamesRequest) ([]string, error)
	StyleSheet(ctx context.Context, req studio.SheetRequest) (studio.Sheet, error)
	SongWords(ctx context.Context, req studio.WordsRequest) (studio.Words, error)
	CoverBrief(ctx context.Context, req studio.CoverBriefRequest) (api.CoverRequest, error)
}

// LLM is the language model that holds the conversation. *llmwire.Client is one.
type LLM interface {
	Chat(ctx context.Context, req llmwire.ChatRequest) (*llmwire.ChatResponse, []llmwire.Warning, error)
}

// Config is what a Chat is built from. Every field but Log, Painter and Searcher is required.
type Config struct {
	Store    Store
	Studio   Studio
	Recorder api.Recorder
	// Listener listens to the tunes dropped on the song; a recording waits here for one that is just arriving.
	Listener api.Listener
	Notifier api.Notifier
	// Painter makes the covers; nil where there is no image service. The conversation then says that covers are
	// not to be had and goes on.
	Painter api.Painter
	// Searcher is the web search a reference is read up with when the person asks for it; nil where there is
	// none. A reference is first written from what the writing model knows, with or without it.
	Searcher api.Searcher
	// Fetcher reads the pages a search found, for the words of a song that exists; nil where there is none.
	// Such words can then not be looked up.
	Fetcher api.Fetcher
	// LLM holds the conversation with the model of the registry id Model.
	LLM   LLM
	Model string
	Log   *slog.Logger
}

// RoleChat is the role under which the conversation's calls are recorded.
const RoleChat = "chat"

// Errors of Say.
var (
	// ErrEmpty refuses a message that says nothing.
	ErrEmpty = errors.New("chat: empty message")
	// ErrClosed refuses a message after Shutdown.
	ErrClosed = errors.New("chat: shutting down")
)

// Chat answers what users say, one answer per song at a time. It implements api.Talker.
type Chat struct {
	store  Store
	studio Studio
	rec    api.Recorder
	tunes  api.Listener
	notify api.Notifier
	paint  api.Painter  // nil without an image service
	search api.Searcher // nil without a web search
	fetch  api.Fetcher  // nil without a way to read a page
	llm    LLM
	model  string
	log    *slog.Logger

	// base is cancelled when Shutdown runs out of patience; every answer hangs off it.
	base context.Context
	stop context.CancelFunc

	mu     sync.Mutex
	lines  map[string]*line // by song; present while the song has an answer running or waiting
	closed bool
	wg     sync.WaitGroup // the goroutines that answer, and Says in flight
}

var _ api.Talker = (*Chat)(nil)

// line is one song's messages waiting for their answer.
type line struct {
	waiting []job
	// cancel stops the answer being written; nil between answers.
	cancel context.CancelFunc
	// ended is closed once the answer being written has ended, its note included; nil between answers.
	ended chan struct{}
}

// job is a stored message that wants an answer.
type job struct {
	item store.Item
	msg  api.Message
}

// New builds the conversation.
func New(cfg Config) *Chat {
	if cfg.Log == nil {
		cfg.Log = slog.Default()
	}
	base, stop := context.WithCancel(context.Background())
	return &Chat{
		store: cfg.Store, studio: cfg.Studio, rec: cfg.Recorder, tunes: cfg.Listener, notify: cfg.Notifier,
		paint: cfg.Painter, search: cfg.Searcher, fetch: cfg.Fetcher,
		llm: cfg.LLM, model: cfg.Model, log: cfg.Log,
		base: base, stop: stop, lines: map[string]*line{},
	}
}

// Say stores the message in the song's thread and answers it in the background. A message that arrives while the
// song's answer is being written waits for it.
func (c *Chat) Say(ctx context.Context, songID string, msg api.Message) error {
	msg.Text = strings.TrimSpace(msg.Text)
	if msg.Text == "" {
		return ErrEmpty
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return ErrClosed
	}
	c.wg.Add(1) // Shutdown waits until this message is either refused or in its line
	c.mu.Unlock()
	defer c.wg.Done()

	if _, err := c.store.Song(ctx, songID); err != nil {
		return err
	}
	data := ""
	if len(msg.Marks) > 0 {
		raw, err := json.Marshal(map[string]any{"marks": msg.Marks})
		if err != nil {
			return err
		}
		data = string(raw)
	}
	item, err := c.store.AddItem(ctx, store.Item{SongID: songID, Kind: store.ItemUser, Text: msg.Text, Data: data})
	if err != nil {
		return err
	}

	c.mu.Lock()
	l := c.lines[songID]
	if l == nil {
		l = &line{}
		c.lines[songID] = l
		c.wg.Add(1)
		go c.work(songID)
	}
	l.waiting = append(l.waiting, job{item: item, msg: msg})
	c.mu.Unlock()
	// Told only now: whoever reads the thread on this must already find the song being answered.
	c.notify.Changed(songID)
	return nil
}

// Cancel stops the answer being written for the song and drops the messages waiting behind it: who says stop
// does not want the next answer to start instead. It returns once that answer has ended, so nothing of it reaches
// the thread or the recording queue afterwards. The answer ends as soon as its context does; what it was waiting
// for is abandoned through that context.
func (c *Chat) Cancel(songID string) {
	c.mu.Lock()
	l := c.lines[songID]
	if l == nil {
		c.mu.Unlock()
		return
	}
	dropped := len(l.waiting) > 0
	l.waiting = nil
	ended := l.ended
	if l.cancel != nil {
		l.cancel()
	}
	c.mu.Unlock()

	if ended != nil {
		// Waited for without the lock: the answer needs it to end. It tells the watchers itself.
		<-ended
		return
	}
	if dropped {
		// No answer was being written, so none will tell that the song is no longer waiting for one.
		c.notify.Changed(songID)
	}
}

// Answering reports whether an answer for the song is being written or a message of it waits its turn. It is kept
// in memory only: after a restart nothing is being answered.
func (c *Chat) Answering(songID string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	l := c.lines[songID]
	return l != nil && (l.ended != nil || len(l.waiting) > 0)
}

// Shutdown takes no more messages and waits for the answers being written and waiting. When ctx ends first it
// stops them, waits for that, and returns ctx's error.
func (c *Chat) Shutdown(ctx context.Context) error {
	c.mu.Lock()
	c.closed = true
	c.mu.Unlock()

	done := make(chan struct{})
	go func() {
		c.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		c.stop()
		<-done
		return ctx.Err()
	}
}

// work answers the song's messages one after the other and ends when none waits.
func (c *Chat) work(songID string) {
	defer c.wg.Done()
	for {
		c.mu.Lock()
		l := c.lines[songID]
		if len(l.waiting) == 0 || c.base.Err() != nil {
			delete(c.lines, songID)
			c.mu.Unlock()
			return
		}
		j := l.waiting[0]
		l.waiting = l.waiting[1:]
		ctx, cancel := context.WithCancel(c.base)
		ended := make(chan struct{})
		l.cancel, l.ended = cancel, ended
		c.mu.Unlock()

		c.answer(ctx, songID, j)

		c.mu.Lock()
		l.cancel, l.ended = nil, nil
		c.mu.Unlock()
		cancel()
		// The answer's last write was announced while it still counted as being written; this tells that it no
		// longer is. Before ended closes: who waited for the answer to end hears nothing of it afterwards.
		c.notify.Changed(songID)
		close(ended)
	}
}

// answer runs one turn and, when it fails, leaves a note in the thread: a plain sentence and the message to send
// again. Why it failed goes to the log only.
func (c *Chat) answer(ctx context.Context, songID string, j job) {
	err := c.safeTurn(ctx, songID, j)
	if err == nil {
		return
	}
	text, fix := sayFailed, j.msg.Text
	switch {
	case ctx.Err() != nil:
		text = sayStopped
		c.log.InfoContext(ctx, "chat: answer stopped", "song", songID)
	case errors.Is(err, studio.ErrLyricsTooLong):
		// The text that came out too long was never stored, so there is nothing to shorten: the wish itself is
		// sent again, with the length said.
		text, fix = sayTooLong, j.msg.Text+fixTooLong
		c.log.WarnContext(ctx, "chat: turn failed", "song", songID, "err", err)
	default:
		c.log.ErrorContext(ctx, "chat: turn failed", "song", songID, "err", err)
	}
	fields := map[string]any{"fix": fix}
	if len(j.msg.Marks) > 0 {
		// Sending the message again must point at what it pointed at.
		fields["marks"] = j.msg.Marks
	}
	data, _ := json.Marshal(fields)
	// The note is written even though the turn's context may be over.
	_, err = c.store.AddItem(context.WithoutCancel(ctx), store.Item{
		SongID: songID, Kind: store.ItemNote, Text: text, Data: string(data),
	})
	if err != nil {
		c.log.ErrorContext(ctx, "chat: writing the note", "song", songID, "err", err)
		return
	}
	c.notify.Changed(songID)
}

// safeTurn is turn, with a panic turned into a failed turn: one bad answer must not take the app down.
func (c *Chat) safeTurn(ctx context.Context, songID string, j job) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("chat: panic in turn: %v", r)
		}
	}()
	return c.turn(ctx, songID, j)
}
