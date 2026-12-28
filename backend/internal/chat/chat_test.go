package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/trick77/ship/kit/waittest"
	"github.com/trick77/toolkit/llmwire"

	"github.com/trick77/jamsession/backend/internal/api"
	"github.com/trick77/jamsession/backend/internal/store"
	"github.com/trick77/jamsession/backend/internal/studio"
)

// fakeLLM answers through fn and keeps what it was asked.
type fakeLLM struct {
	mu   sync.Mutex
	reqs []llmwire.ChatRequest
	fn   func(ctx context.Context, req llmwire.ChatRequest) (*llmwire.ChatResponse, error)
}

func (f *fakeLLM) Chat(ctx context.Context, req llmwire.ChatRequest) (*llmwire.ChatResponse, []llmwire.Warning, error) {
	f.mu.Lock()
	f.reqs = append(f.reqs, req)
	fn := f.fn
	f.mu.Unlock()
	resp, err := fn(ctx, req)
	if err != nil {
		return nil, nil, err
	}
	in, out := int64(300), int64(20)
	resp.Usage.Input.Total, resp.Usage.Output.Total = &in, &out
	resp.Usage.Cost.NanoUSD = 900
	return resp, nil, nil
}

func (f *fakeLLM) requests() []llmwire.ChatRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.reqs)
}

// asked is what the user said in the message a request answers: its last user message up to the song's state.
func asked(req llmwire.ChatRequest) string {
	for i := len(req.Messages) - 1; i >= 0; i-- {
		if m := req.Messages[i]; m.Role == llmwire.RoleUser {
			text, _, _ := strings.Cut(m.Text, "\n")
			return text
		}
	}
	return ""
}

// toolResults are the function results a request carries, in order.
func toolResults(req llmwire.ChatRequest) []string {
	var out []string
	for _, m := range req.Messages {
		if m.Role == llmwire.RoleTool {
			out = append(out, m.Text)
		}
	}
	return out
}

func says(text string) *llmwire.ChatResponse { return &llmwire.ChatResponse{Content: text} }

func does(calls ...llmwire.ToolCall) *llmwire.ChatResponse {
	for i := range calls {
		calls[i].ID = fmt.Sprintf("call-%d", i)
	}
	return &llmwire.ChatResponse{ToolCalls: calls}
}

func call(name, args string) llmwire.ToolCall { return llmwire.ToolCall{Name: name, Arguments: args} }

// script answers with the steps in order.
func script(steps ...*llmwire.ChatResponse) func(context.Context, llmwire.ChatRequest) (*llmwire.ChatResponse, error) {
	var mu sync.Mutex
	return func(context.Context, llmwire.ChatRequest) (*llmwire.ChatResponse, error) {
		mu.Lock()
		defer mu.Unlock()
		if len(steps) == 0 {
			return nil, errors.New("fake: script exhausted")
		}
		step := *steps[0]
		steps = steps[1:]
		return &step, nil
	}
}

type fakeStudio struct {
	mu     sync.Mutex
	drafts []studio.DraftRequest
	lyrics []studio.LyricsRequest
	styles []studio.StyleRequest
	names  []studio.NamesRequest
	sheets []studio.SheetRequest
	covers []studio.CoverBriefRequest
	err    error
	// sheetErr and coverErr fail only the style sheet and the cover brief.
	sheetErr error
	coverErr error
	doPanic  bool
	draft    studio.Draft
	// sheet, when set, changes the style sheet the fake would write: what it describes and how well it knows it.
	sheet func(*studio.Sheet)
	// words are the requests for a song's words; wordsName, when set, is the name the fake gives the song, and
	// wordsErr fails the request.
	words     []studio.WordsRequest
	wordsName string
	wordsBody string // the words found, where not theWords
	// wordsTitle is the song's own name as the fake gives it; none unless set.
	wordsTitle string
	wordsErr   error
}

// theTraits is what the fake studio writes into every style sheet.
const theTraits = "Slow folk rock, hushed male vocal, brushed drums, wide dry mix"

// StyleSheet describes what was asked for under the name it was asked by, as something the model knows, and names
// every page it was given as a source.
func (f *fakeStudio) StyleSheet(_ context.Context, req studio.SheetRequest) (studio.Sheet, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sheets = append(f.sheets, req)
	sh := studio.Sheet{Kind: store.SheetArtist, Name: req.Query, Known: true, Summary: "Calm and wide.", Traits: theTraits}
	for _, r := range req.Results {
		sh.Sources = append(sh.Sources, store.Source{Title: r.Title, URL: r.URL})
	}
	if f.sheet != nil {
		f.sheet(&sh)
	}
	return sh, f.sheetErr
}

// theWords are the words the fake studio finds on the pages of every song.
const theWords = "[Verse 1]\nDer Zug fährt los\nIch weiss nicht wohin\n\n[Chorus]\nNach Chur, nach Chur"

// SongWords finds theWords on the first page it is given, under the name asked by; none without a page.
func (f *fakeStudio) SongWords(_ context.Context, req studio.WordsRequest) (studio.Words, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.words = append(f.words, req)
	if f.wordsErr != nil {
		return studio.Words{}, f.wordsErr
	}
	if len(req.Pages) == 0 {
		return studio.Words{}, studio.ErrNoWords
	}
	name := req.Query
	if f.wordsName != "" {
		name = f.wordsName
	}
	body := theWords
	if f.wordsBody != "" {
		body = f.wordsBody
	}
	return studio.Words{Name: name, Title: f.wordsTitle, Lyrics: body, Language: "de", Source: req.Pages[0].URL}, nil
}

func (f *fakeStudio) wordsRequests() []studio.WordsRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.words)
}

// fakeFetcher reads every page as its address in brackets, except those in fail.
type fakeFetcher struct {
	mu   sync.Mutex
	read []string
	fail map[string]bool
}

func (f *fakeFetcher) Fetch(_ context.Context, url string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.read = append(f.read, url)
	if f.fail[url] {
		return "", errors.New("503")
	}
	return "<" + url + ">", nil
}

func (f *fakeFetcher) fetched() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.read)
}

func (f *fakeStudio) sheetRequests() []studio.SheetRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.sheets)
}

// CoverBrief answers a brief that names no base: saying which picture is changed is the caller's.
func (f *fakeStudio) CoverBrief(_ context.Context, req studio.CoverBriefRequest) (api.CoverRequest, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.covers = append(f.covers, req)
	out := api.CoverRequest{Summary: "Ein Bus im Regen.", Prompt: "35mm film photograph, a bus in the rain"}
	if req.Lettering {
		out.Lettering = req.Title
	}
	return out, f.coverErr
}

func (f *fakeStudio) coverBriefs() []studio.CoverBriefRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.covers)
}

type painted struct {
	songID string
	req    api.CoverRequest
}

// fakePainter keeps what it was asked to paint. It adds no card: the tests that need a cover put one in the store.
type fakePainter struct {
	mu    sync.Mutex
	calls []painted
	err   error
}

func (f *fakePainter) Paint(_ context.Context, songID string, req api.CoverRequest) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, painted{songID, req})
	return fmt.Sprintf("cover%d", len(f.calls)), f.err
}

func (f *fakePainter) Cancel(context.Context, string) error { return nil }

func (f *fakePainter) paintings() []painted {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

// fakeSearcher finds the same pages for every query and keeps the queries.
type fakeSearcher struct {
	mu      sync.Mutex
	queries []string
	found   []api.SearchResult
	err     error
}

func (f *fakeSearcher) Search(_ context.Context, query string) ([]api.SearchResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queries = append(f.queries, query)
	return slices.Clone(f.found), f.err
}

func (f *fakeSearcher) asked() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.queries)
}

var theDraft = studio.Draft{
	Titles:   []string{"Komm heim", "Die offene Tür", "Linie 31"},
	Lyrics:   "[Verse 1]\nDer Bus fährt ohne mich\nIch steh im Regen da\n\n[Chorus]\nKomm heim, komm heim",
	Language: "de",
	Style:    store.Style{Summary: "eher langsam, warme Frauenstimme", Caption: "Indie folk, soft female vocal, acoustic guitar", BPM: 84},
}

func (f *fakeStudio) Draft(_ context.Context, req studio.DraftRequest) (studio.Draft, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.doPanic {
		panic("boom")
	}
	f.drafts = append(f.drafts, req)
	if f.draft.Lyrics != "" {
		return f.draft, f.err
	}
	return theDraft, f.err
}

func (f *fakeStudio) RewriteLyrics(_ context.Context, req studio.LyricsRequest) (studio.Lyrics, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lyrics = append(f.lyrics, req)
	return studio.Lyrics{Body: req.Lyrics + "\nneu " + req.Instruction, Language: "de"}, f.err
}

func (f *fakeStudio) ChangeStyle(_ context.Context, req studio.StyleRequest) (store.Style, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.styles = append(f.styles, req)
	return store.Style{Summary: "neu: " + req.Instruction, Caption: "Slow piano ballad, soft female vocal"}, f.err
}

func (f *fakeStudio) SuggestNames(_ context.Context, req studio.NamesRequest) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.names = append(f.names, req)
	return []string{"Erster", "Zweiter", "Dritter"}, f.err
}

type recorded struct {
	songID, lyricsID, styleID string
	count                     int
}

type retaken struct {
	songID, takeID string
	seconds        float64
	count          int
}

type fakeRecorder struct {
	mu      sync.Mutex
	calls   []recorded
	retakes []retaken
	err     error
	// model is the music model the worker reports; empty while it is away.
	model string
}

func (f *fakeRecorder) Retake(_ context.Context, songID, takeID string, seconds float64, count int) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.retakes = append(f.retakes, retaken{songID, takeID, seconds, count})
	return "rec2", f.err
}

func (f *fakeRecorder) retaken() []retaken {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.retakes)
}

func (f *fakeRecorder) Record(_ context.Context, songID, lyricsID, styleID string, count int) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, recorded{songID, lyricsID, styleID, count})
	return "rec1", f.err
}

func (f *fakeRecorder) Cancel(context.Context, string) error { return nil }
func (f *fakeRecorder) Status(context.Context) api.Status {
	f.mu.Lock()
	defer f.mu.Unlock()
	return api.Status{Model: f.model}
}

func (f *fakeRecorder) recordings() []recorded {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

type fakeNotifier struct {
	mu sync.Mutex
	n  map[string]int
	// on, when set, is asked at every change what a watcher would then read; its answers are kept in read.
	on   func(songID string) bool
	read []bool
}

func (f *fakeNotifier) Changed(songID string) {
	f.mu.Lock()
	on := f.on
	f.mu.Unlock()
	var got bool
	if on != nil {
		got = on(songID) // outside the lock, as a watcher reads
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.n == nil {
		f.n = map[string]int{}
	}
	f.n[songID]++
	if on != nil {
		f.read = append(f.read, got)
	}
}

func (f *fakeNotifier) reads() []bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.read)
}

func (f *fakeNotifier) count(songID string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.n[songID]
}

// runStore is the real store, remembering the calls it was asked to record.
type runStore struct {
	*store.Store
	mu   sync.Mutex
	runs []store.Run
}

func (s *runStore) AddRun(ctx context.Context, r store.Run) error {
	s.mu.Lock()
	s.runs = append(s.runs, r)
	s.mu.Unlock()
	return s.Store.AddRun(ctx, r)
}

type env struct {
	t      *testing.T
	st     *runStore
	llm    *fakeLLM
	studio *fakeStudio
	rec    *fakeRecorder
	tunes  *fakeListener
	note   *fakeNotifier
	// paint and search are nil in an app without an image service and without a web search.
	paint  *fakePainter
	search *fakeSearcher
	// fetch reads the pages a search found; there is one wherever there is a search.
	fetch *fakeFetcher
	chat  *Chat
}

// newEnv is an app without an image service and without a web search.
func newEnv(t *testing.T, fn func(context.Context, llmwire.ChatRequest) (*llmwire.ChatResponse, error)) *env {
	t.Helper()
	return newEnvWith(t, fn, nil, nil)
}

// newFullEnv is an app that can paint covers and search the web.
func newFullEnv(t *testing.T, fn func(context.Context, llmwire.ChatRequest) (*llmwire.ChatResponse, error)) *env {
	t.Helper()
	return newEnvWith(t, fn, &fakePainter{}, &fakeSearcher{found: []api.SearchResult{
		{Title: "Seite eins", URL: "https://example.org/1", Content: "ruhig"},
		{Title: "Seite zwei", URL: "https://example.org/2", Content: "weit"},
		{Title: "Seite drei", URL: "https://example.org/3", Content: "warm"},
		{Title: "Seite vier", URL: "https://example.org/4", Content: "trocken"},
		{Title: "Seite fünf", URL: "https://example.org/5", Content: "langsam"},
	}})
}

func newEnvWith(t *testing.T, fn func(context.Context, llmwire.ChatRequest) (*llmwire.ChatResponse, error), paint *fakePainter, search *fakeSearcher) *env {
	t.Helper()
	db, err := store.Open(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e := &env{t: t, st: &runStore{Store: db}, llm: &fakeLLM{fn: fn}, studio: &fakeStudio{}, rec: &fakeRecorder{}, note: &fakeNotifier{},
		paint: paint, search: search, tunes: &fakeListener{st: db}}
	cfg := Config{
		Store: e.st, Studio: e.studio, Recorder: e.rec, Listener: e.tunes, Notifier: e.note, LLM: e.llm, Model: "glm-5.3-flash",
		Log: slog.New(slog.DiscardHandler),
	}
	// A nil *fakePainter in the interface would not be a nil Painter.
	if paint != nil {
		cfg.Painter = paint
	}
	if search != nil {
		e.fetch = &fakeFetcher{}
		cfg.Searcher, cfg.Fetcher = search, e.fetch
	}
	e.chat = New(cfg)
	t.Cleanup(func() {
		// The test is over: whatever still runs is stopped, not waited for.
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_ = e.chat.Shutdown(ctx)
		_ = db.Close()
	})
	return e
}

func (e *env) song() store.Song {
	e.t.Helper()
	s, err := e.st.CreateSong(e.t.Context(), "")
	if err != nil {
		e.t.Fatal(err)
	}
	return s
}

// written is a song that already has a text and a style that count.
func (e *env) written() (store.Song, store.Lyrics, store.Style) {
	e.t.Helper()
	ctx := e.t.Context()
	s := e.song()
	l, err := e.st.AddLyrics(ctx, s.ID, theDraft.Lyrics, "de")
	if err != nil {
		e.t.Fatal(err)
	}
	style := theDraft.Style
	style.SongID = s.ID
	st, err := e.st.AddStyle(ctx, style)
	if err != nil {
		e.t.Fatal(err)
	}
	if err := errors.Join(e.st.UseLyrics(ctx, s.ID, l.ID), e.st.UseStyle(ctx, s.ID, st.ID), e.st.SetTitle(ctx, s.ID, "Komm heim")); err != nil {
		e.t.Fatal(err)
	}
	return e.thread(s.ID).Song, l, st
}

func (e *env) thread(songID string) store.Thread {
	e.t.Helper()
	th, err := e.st.Thread(context.WithoutCancel(e.t.Context()), songID)
	if err != nil {
		e.t.Fatal(err)
	}
	return th
}

func (e *env) say(songID, text string, marks ...api.Mark) {
	e.t.Helper()
	if err := e.chat.Say(e.t.Context(), songID, api.Message{Text: text, Marks: marks}); err != nil {
		e.t.Fatal(err)
	}
}

func kinds(th store.Thread) string {
	var out []string
	for _, it := range th.Items {
		out = append(out, it.Kind)
	}
	return strings.Join(out, " ")
}

func ofKind(th store.Thread, kind string) []store.Item {
	var out []store.Item
	for _, it := range th.Items {
		if it.Kind == kind {
			out = append(out, it)
		}
	}
	return out
}

// answered waits until the song's thread holds n items of that kind and returns the thread.
func (e *env) answered(songID, kind string, n int) store.Thread {
	e.t.Helper()
	var th store.Thread
	waittest.For(e.t, fmt.Sprintf("%d %s item(s) in the thread", n, kind), func() bool {
		th = e.thread(songID)
		return len(ofKind(th, kind)) >= n
	})
	// The item is written before the answer's goroutine is done with the turn; what the turn did after it
	// (nothing, today) would be missed. Wait for the line to empty so the assertions see a finished turn.
	waittest.For(e.t, "the answer to finish", func() bool {
		e.chat.mu.Lock()
		defer e.chat.mu.Unlock()
		l := e.chat.lines[songID]
		return l == nil || (l.cancel == nil && len(l.waiting) == 0) || len(ofKind(e.thread(songID), kind)) > n
	})
	return e.thread(songID)
}

func data(t *testing.T, it store.Item) map[string]any {
	t.Helper()
	var d map[string]any
	if err := json.Unmarshal([]byte(it.Data), &d); err != nil {
		t.Fatalf("item %s data %q: %v", it.Kind, it.Data, err)
	}
	return d
}

func TestFirstTurn(t *testing.T) {
	e := newEnv(t, script(
		does(call(toolWriteSong, `{"idea":"ein Lied übers Heimkommen, Folk"}`)),
		does(call(toolRecord, ``)), // the model asks again for what write_song already started
		says("Ich habe Text und Stil geschrieben und nehme drei Varianten auf. Das dauert ein paar Minuten, heißt es.\n"+
			">> Refrain eingängiger\n>> Langsamer\n>> refrain eingängiger\n>> Anderer Titel\n>> Zu viel"),
	))
	other := e.song()
	if err := e.st.SetTitle(t.Context(), other.ID, "Schon vergeben"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.AddExclusion(t.Context(), "", "kein Autotune"); err != nil {
		t.Fatal(err)
	}
	s := e.song()
	e.say(s.ID, "  Schreib mir ein Lied übers Heimkommen  ")

	th := e.answered(s.ID, store.ItemAssistant, 1)
	if got, want := kinds(th), "user names lyrics style assistant"; got != want {
		t.Fatalf("thread %q, want %q", got, want)
	}
	if th.Items[0].Text != "Schreib mir ein Lied übers Heimkommen" {
		t.Errorf("user item %q", th.Items[0].Text)
	}
	names := data(t, th.Items[1])
	if names["what"] != "title" || fmt.Sprint(names["names"]) != "[Komm heim Die offene Tür Linie 31]" {
		t.Errorf("names card %v", names)
	}
	if th.Song.Title != "Komm heim" {
		t.Errorf("title %q, want the first idea", th.Song.Title)
	}
	if len(th.Lyrics) != 1 || len(th.Styles) != 1 {
		t.Fatalf("versions: %d lyrics, %d styles", len(th.Lyrics), len(th.Styles))
	}
	lyrics, style := th.Lyrics[0], th.Styles[0]
	if lyrics.Body != theDraft.Lyrics || lyrics.Language != "de" || style.Caption != theDraft.Style.Caption || style.BPM != 84 {
		t.Errorf("stored versions %+v %+v", lyrics, style)
	}
	if th.Song.LyricsID != lyrics.ID || th.Song.StyleID != style.ID {
		t.Errorf("the first versions do not count: %+v", th.Song)
	}
	if lyrics.BaseID != "" {
		t.Errorf("a first draft names %q as its base", lyrics.BaseID)
	}
	if th.Items[2].Ref != lyrics.ID || th.Items[3].Ref != style.ID {
		t.Errorf("cards point at %q and %q", th.Items[2].Ref, th.Items[3].Ref)
	}
	if got := e.rec.recordings(); len(got) != 1 || got[0] != (recorded{s.ID, lyrics.ID, style.ID, 3}) {
		t.Errorf("recordings %+v, want exactly one of the first versions in 3 variants", got)
	}

	last := th.Items[4]
	if want := "Ich habe Text und Stil geschrieben und nehme drei Varianten auf. Das dauert ein paar Minuten, heisst es."; last.Text != want {
		t.Errorf("answer %q", last.Text)
	}
	if got := fmt.Sprint(data(t, last)["suggestions"]); got != "[Refrain eingängiger Langsamer Anderer Titel]" {
		t.Errorf("suggestions %s", got)
	}

	if len(e.studio.drafts) != 1 {
		t.Fatalf("drafts %d", len(e.studio.drafts))
	}
	d := e.studio.drafts[0]
	if d.SongID != s.ID || d.Idea != "ein Lied übers Heimkommen, Folk" || d.Said != "Schreib mir ein Lied übers Heimkommen" ||
		!slices.Equal(d.Exclusions, []string{"kein Autotune"}) || !slices.Equal(d.Taken, []string{"Schon vergeben"}) {
		t.Errorf("draft request %+v", d)
	}

	reqs := e.llm.requests()
	if len(reqs) != 3 {
		t.Fatalf("model calls %d, want 3", len(reqs))
	}
	// To some function, not to write_song by name: a song may also begin with the words of one that exists.
	if reqs[0].ToolChoice != (llmwire.ToolChoice{Mode: llmwire.ToolChoiceRequired}) {
		t.Errorf("a song with nothing written does not hold the model to acting: %+v", reqs[0].ToolChoice)
	}
	if reqs[1].ToolChoice.Mode != llmwire.ToolChoiceUnset {
		t.Errorf("later rounds are held to a function: %+v", reqs[1].ToolChoice)
	}
	first := reqs[0].Messages
	if first[0].Role != llmwire.RoleSystem || len(first) != 2 || !strings.Contains(first[1].Text, "none yet (nothing is written)") ||
		!strings.Contains(first[1].Text, "kein Autotune (all songs)") {
		t.Errorf("first request: %+v", first)
	}
	if res := toolResults(reqs[2]); len(res) != 2 || !strings.Contains(res[0], "first recording has started") ||
		!strings.Contains(res[1], "already started") {
		t.Errorf("function results %q", res)
	}
	client := llmwire.New(llmwire.Config{})
	for i, req := range reqs {
		if _, err := client.Validate(req); err != nil {
			t.Errorf("the registry refuses request %d: %v", i, err)
		}
	}

	e.st.mu.Lock()
	runs := slices.Clone(e.st.runs)
	e.st.mu.Unlock()
	if len(runs) != 3 {
		t.Fatalf("runs %d, want one per model call", len(runs))
	}
	for _, r := range runs {
		if r.SongID != s.ID || r.Role != RoleChat || r.Model != "glm-5.3-flash" || r.Prompt != PromptChat ||
			r.InputTokens != 300 || r.OutputTokens != 20 || r.CostNanoUSD != 900 {
			t.Errorf("run %+v", r)
		}
	}
	// user, names, lyrics, style, made current, answer: every write was announced.
	if n := e.note.count(s.ID); n < 6 {
		t.Errorf("notified %d times, want at least 6", n)
	}
}

// "Only text and style for now": the first draft starts nothing by itself when the person said so.
func TestFirstTurn_nothingStartedWhenAskedNotTo(t *testing.T) {
	e := newFullEnv(t, script(
		does(call(toolWriteSong, `{"idea":"ein Lied übers Heimkommen","no_recording":true}`)),
		says("Text und Stil sind da."),
	))
	s := e.song()
	e.say(s.ID, "Ein Lied übers Heimkommen, aber noch nicht aufnehmen und kein Cover")

	th := e.answered(s.ID, store.ItemAssistant, 1)
	if th.Song.LyricsID == "" || th.Song.StyleID == "" {
		t.Errorf("the first versions do not count: %+v", th.Song)
	}
	if got := e.rec.recordings(); len(got) != 0 {
		t.Errorf("recordings %+v, want none", got)
	}
	if got := e.paint.paintings(); len(got) != 0 {
		t.Errorf("covers %+v, want none", got)
	}
	res := toolResults(e.llm.requests()[1])
	if len(res) != 1 || !strings.Contains(res[0], "No recording was started") || strings.Contains(res[0], "cover") {
		t.Errorf("function result %q", res)
	}
}

func TestFirstTurn_modelDoesNotAct(t *testing.T) {
	e := newEnv(t, script(says("Worum soll es denn gehen?")))
	s := e.song()
	e.say(s.ID, "Etwas mit Regen")

	th := e.answered(s.ID, store.ItemAssistant, 1)
	if got, want := kinds(th), "user names lyrics style assistant"; got != want {
		t.Fatalf("thread %q, want %q", got, want)
	}
	if th.Items[4].Text != sayFirstSong {
		t.Errorf("answer %q: the model's question must not be shown, the song is written", th.Items[4].Text)
	}
	if len(e.rec.recordings()) != 1 || th.Song.LyricsID == "" {
		t.Errorf("recordings %d, song %+v", len(e.rec.recordings()), th.Song)
	}
	if e.studio.drafts[0].Idea != "Etwas mit Regen" {
		t.Errorf("idea %q", e.studio.drafts[0].Idea)
	}
}

func TestLaterChangeDoesNotCount(t *testing.T) {
	e := newEnv(t, script(
		does(call(toolChangeLyrics, `{"instruction":"trauriger"}`), call(toolChangeStyle, `{"instruction":"langsamer"}`)),
		says("Die neue Fassung liegt bereit. Übernimm sie, wenn sie dir gefällt.\n>> Nochmal aufnehmen"),
		does(call(toolChangeLyrics, `{"instruction":"noch trauriger","base":"latest"}`), call(toolChangeStyle, `{"instruction":"wärmer","base":"latest"}`)),
		says("Jetzt ist sie noch trauriger."),
	))
	s, lyrics, style := e.written()
	marks := []api.Mark{
		{Kind: api.MarkLine, Ref: lyrics.ID, Line: 2, Label: "Strophe 1, Zeile 2"},
		{Kind: api.MarkMoment, Ref: "take1", Seconds: 42, Label: "0:42"},
		{Kind: api.MarkLine, Ref: lyrics.ID, Line: 3, Label: "Refrain, Zeile 1"},
	}
	e.say(s.ID, "Mach das trauriger und langsamer", marks...)

	th := e.answered(s.ID, store.ItemAssistant, 1)
	if got, want := kinds(th), "user lyrics style assistant"; got != want {
		t.Fatalf("thread %q, want %q", got, want)
	}
	if len(th.Lyrics) != 2 || len(th.Styles) != 2 {
		t.Fatalf("versions: %d lyrics, %d styles", len(th.Lyrics), len(th.Styles))
	}
	if th.Song.LyricsID != lyrics.ID || th.Song.StyleID != style.ID {
		t.Errorf("a change took itself over: %+v", th.Song)
	}
	if th.Items[1].Ref != th.Lyrics[1].ID || th.Items[2].Ref != th.Styles[1].ID {
		t.Errorf("cards do not show the new versions")
	}
	if got := th.Lyrics[1].BaseID; got != lyrics.ID {
		t.Errorf("the new version's base is %q, want the version that counts %q", got, lyrics.ID)
	}
	if len(e.rec.recordings()) != 0 {
		t.Errorf("a change recorded by itself: %+v", e.rec.recordings())
	}
	var stored struct{ Marks []api.Mark }
	if err := json.Unmarshal([]byte(th.Items[0].Data), &stored); err != nil || !slices.Equal(stored.Marks, marks) {
		t.Errorf("marks stored as %q (%v)", th.Items[0].Data, err)
	}

	lr := e.studio.lyrics[0]
	if !slices.Equal(lr.Lines, []int{2, 3}) || lr.Lyrics != lyrics.Body || lr.Instruction != "trauriger" || lr.Language != "de" ||
		lr.Style.Caption != style.Caption || lr.SongID != s.ID {
		t.Errorf("lyrics request %+v", lr)
	}
	sr := e.studio.styles[0]
	if sr.Style.Caption != style.Caption || sr.Style.BPM != 84 || sr.Instruction != "langsamer" || sr.Lyrics != lyrics.Body {
		t.Errorf("style request %+v", sr)
	}
	req := e.llm.requests()[0]
	if msg := req.Messages[len(req.Messages)-1].Text; !strings.Contains(msg, `line 2 of the text: "Ich steh im Regen da"`) ||
		!strings.Contains(msg, "second 42 (0:42) of a recording that is gone") {
		t.Errorf("the model is not told what the message points at:\n%s", msg)
	}
	if res := toolResults(e.llm.requests()[1]); len(res) != 2 || !strings.Contains(res[0], "does NOT count yet") || !strings.Contains(res[1], "does NOT count yet") {
		t.Errorf("function results %q", res)
	}

	// The next message refines the proposal, not the version that counts.
	e.say(s.ID, "noch trauriger und wärmer")
	th = e.answered(s.ID, store.ItemAssistant, 2)
	if len(th.Lyrics) != 3 || th.Song.LyricsID != lyrics.ID || th.Song.StyleID != style.ID {
		t.Fatalf("after the second change: %d lyrics, song %+v", len(th.Lyrics), th.Song)
	}
	if lr := e.studio.lyrics[1]; lr.Lyrics != th.Lyrics[1].Body || len(lr.Lines) != 0 {
		t.Errorf("second lyrics request started from %q with lines %v", lr.Lyrics, lr.Lines)
	}
	if got := th.Lyrics[2].BaseID; got != th.Lyrics[1].ID {
		t.Errorf("the refined version's base is %q, want the proposal %q", got, th.Lyrics[1].ID)
	}
	if sr := e.studio.styles[1]; sr.Style.Summary != "neu: langsamer" {
		t.Errorf("second style request started from %+v", sr.Style)
	}
	second := e.llm.requests()[2]
	if msg := second.Messages[len(second.Messages)-1].Text; !strings.Contains(msg, "Newer text version: proposed, not taken over") ||
		!strings.Contains(msg, "Newer style version: proposed, not taken over: neu: langsamer") {
		t.Errorf("the model is not told about the open proposals:\n%s", msg)
	}
	// The conversation is rebuilt from the thread: the first exchange is there, as plain texts.
	if n := len(second.Messages); n != 4 || second.Messages[1].Role != llmwire.RoleUser ||
		!strings.HasPrefix(second.Messages[1].Text, "Mach das trauriger und langsamer\n(The person points at: line 2") ||
		second.Messages[2].Text != "Die neue Fassung liegt bereit. Übernimm sie, wenn sie dir gefällt." {
		t.Errorf("rebuilt conversation: %+v", second.Messages)
	}
}

func TestChangeLyrics_baseIsTheMarkedVersion(t *testing.T) {
	e := newEnv(t, script(does(call(toolChangeLyrics, `{"instruction":"wärmer"}`)), says("Gemacht.")))
	s, current, _ := e.written()
	// A proposal that was not taken over, and one after it: the line is marked in the middle one.
	marked, err := e.st.AddLyricsFrom(t.Context(), s.ID, current.ID, "[Verse 1]\nEine andere Zeile", "de")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.AddLyricsFrom(t.Context(), s.ID, current.ID, "[Verse 1]\nNoch eine", "de"); err != nil {
		t.Fatal(err)
	}
	e.say(s.ID, "die hier wärmer", api.Mark{Kind: api.MarkLine, Ref: marked.ID, Line: 1, Label: "Strophe 1, Zeile 1"})

	th := e.answered(s.ID, store.ItemAssistant, 1)
	if len(th.Lyrics) != 4 {
		t.Fatalf("lyrics versions %d, want 4", len(th.Lyrics))
	}
	if got := th.Lyrics[3].BaseID; got != marked.ID {
		t.Errorf("base %q, want the version the line was marked in %q (current %q)", got, marked.ID, current.ID)
	}
	if lr := e.studio.lyrics[0]; lr.Lyrics != marked.Body {
		t.Errorf("rewritten from %q", lr.Lyrics)
	}
}

// TestToolSchemas checks what every endpoint that validates function schemas checks: no null anywhere, and
// "required" either absent or a list of names the function has.
func TestToolSchemas(t *testing.T) {
	var noNull func(path string, v any)
	noNull = func(path string, v any) {
		switch v := v.(type) {
		case nil:
			t.Errorf("%s is null", path)
		case map[string]any:
			for k, sub := range v {
				noNull(path+"."+k, sub)
			}
		case []any:
			for i, sub := range v {
				noNull(fmt.Sprintf("%s[%d]", path, i), sub)
			}
		}
	}
	seen := map[string]bool{}
	for _, tool := range tools {
		if tool.Name == "" || seen[tool.Name] {
			t.Errorf("function name %q is empty or used twice", tool.Name)
		}
		seen[tool.Name] = true
		raw, err := json.Marshal(tool.Parameters)
		if err != nil {
			t.Fatalf("%s: %v", tool.Name, err)
		}
		var schema map[string]any
		if err := json.Unmarshal(raw, &schema); err != nil {
			t.Fatalf("%s: parameters %s are not an object: %v", tool.Name, raw, err)
		}
		noNull(tool.Name, schema)
		if schema["type"] != "object" {
			t.Errorf("%s: type %v, want object", tool.Name, schema["type"])
		}
		props, ok := schema["properties"].(map[string]any)
		if !ok {
			t.Errorf("%s: properties %v, want an object", tool.Name, schema["properties"])
		}
		required, has := schema["required"]
		if !has {
			continue
		}
		names, ok := required.([]any)
		if !ok || len(names) == 0 {
			t.Errorf("%s: required is %s, want it left out or a list of names", tool.Name, raw)
			continue
		}
		for _, n := range names {
			name, ok := n.(string)
			if _, known := props[name]; !ok || !known {
				t.Errorf("%s: required names %v, which is no property", tool.Name, n)
			}
		}
	}
	if len(seen) != 17 {
		t.Errorf("%d functions checked, want all 17", len(seen))
	}
	// The function without a required argument is the one that was sent with "required": null.
	if raw, _ := json.Marshal(object(nil, map[string]any{})); strings.Contains(string(raw), "required") {
		t.Errorf("an object with nothing required says %s", raw)
	}
}

func TestChangeCountsWhereNothingDid(t *testing.T) {
	e := newEnv(t, script(
		does(call(toolChangeLyrics, `{"instruction":"kürzer"}`), call(toolChangeStyle, `{"instruction":"lauter"}`)),
		says("Gemacht."),
	))
	s := e.song()
	ctx := t.Context()
	// Versions exist, none was taken over.
	if _, err := e.st.AddLyrics(ctx, s.ID, theDraft.Lyrics, "de"); err != nil {
		t.Fatal(err)
	}
	style := theDraft.Style
	style.SongID = s.ID
	if _, err := e.st.AddStyle(ctx, style); err != nil {
		t.Fatal(err)
	}
	e.say(s.ID, "kürzer und lauter")
	th := e.answered(s.ID, store.ItemAssistant, 1)
	if th.Song.LyricsID != th.Lyrics[1].ID || th.Song.StyleID != th.Styles[1].ID {
		t.Errorf("with nothing that counts the new versions must: %+v", th.Song)
	}
	if e.llm.requests()[0].ToolChoice.Mode != llmwire.ToolChoiceUnset {
		t.Error("a song with versions is held to write_song")
	}
}

func TestManyFunctionsInOneTurn(t *testing.T) {
	e := newEnv(t, script(
		does(
			call(toolSuggestNames, `{"what":"artist","instruction":"auf Englisch"}`),
			call(toolSuggestNames, `{"what":"title"}`),
			call(toolSuggestNames, `{"what":"genre"}`),
			call(toolSetTitle, `{"title":" Linie 31 "}`),
			call(toolSetTitle, `{"title":" "}`),
			call(toolSetArtist, `{"name":"Die Pendler"}`),
			call(toolSetArtist, `{}`),
			call(toolExclude, `{"text":"keine Trap-Hi-Hats","everywhere":true}`),
			call(toolExclude, `{"text":"kein Saxofon"}`),
			call(toolExclude, `{"text":"KEIN SAXOFON"}`),
			call(toolExclude, `{"text":""}`),
			call(toolRemoveExclusion, `{"text":"Autotune"}`),
			call(toolRemoveExclusion, `{"text":"Dudelsack"}`),
			call(toolRemoveExclusion, `{}`),
			call(toolRecord, `{"count":12}`),
			call(toolRecord, `{"count":2}`),
			call(toolWriteSong, `{"idea":"etwas ganz anderes"}`),
			call(toolWriteSong, `{"idea":"und nochmal"}`),
			call("dance", `{}`),
			call(toolChangeLyrics, `not json`),
		),
		says("Alles erledigt."),
	))
	s, lyrics, style := e.written()
	ctx := t.Context()
	if _, err := e.st.AddExclusion(ctx, s.ID, "kein Autotune"); err != nil {
		t.Fatal(err)
	}
	if err := e.st.SetArtist(ctx, e.song().ID, "Schon Da"); err != nil {
		t.Fatal(err)
	}
	e.say(s.ID, "mach alles")

	th := e.answered(s.ID, store.ItemAssistant, 1)
	if got, want := kinds(th), "user names names names lyrics style assistant"; got != want {
		t.Fatalf("thread %q, want %q", got, want)
	}
	if d := data(t, th.Items[1]); d["what"] != "artist" || fmt.Sprint(d["names"]) != "[Erster Zweiter Dritter]" {
		t.Errorf("names card %v", d)
	}
	if th.Song.Title != "Linie 31" || th.Song.Artist != "Die Pendler" {
		t.Errorf("song %+v", th.Song)
	}
	var excl []string
	for _, x := range th.Exclusions {
		excl = append(excl, x.Text+"|"+x.SongID)
	}
	if want := []string{"keine Trap-Hi-Hats|", "kein Saxofon|" + s.ID}; !slices.Equal(excl, want) {
		t.Errorf("exclusions %q, want %q", excl, want)
	}
	if got := e.rec.recordings(); len(got) != 1 || got[0] != (recorded{s.ID, lyrics.ID, style.ID, 8}) {
		t.Errorf("recordings %+v", got)
	}
	// A second song in a song that has one: on cards, not taking anything over, not recording.
	if th.Song.LyricsID != lyrics.ID || th.Song.StyleID != style.ID || len(th.Lyrics) != 2 {
		t.Errorf("write_song on a written song: %+v, %d lyrics", th.Song, len(th.Lyrics))
	}

	artist, title := e.studio.names[0], e.studio.names[1]
	if artist.What != "artist" || artist.Instruction != "auf Englisch" || artist.Lyrics != lyrics.Body || artist.Language != "de" ||
		artist.Style.Caption != style.Caption || !slices.Equal(artist.Taken, []string{"Schon Da"}) {
		t.Errorf("artist names request %+v", artist)
	}
	if title.What != "title" || !slices.Equal(title.Taken, []string{"Komm heim"}) {
		t.Errorf("title names request %+v", title)
	}
	// The draft's titles must differ from every title that exists and from those just suggested.
	if taken := e.studio.drafts[0].Taken; !slices.Contains(taken, "Erster") || !slices.Contains(taken, "Linie 31") {
		t.Errorf("draft taken %q", taken)
	}

	res := toolResults(e.llm.requests()[1])
	if len(res) != 20 {
		t.Fatalf("function results %d, want 20", len(res))
	}
	for i, want := range []string{
		"Name ideas are on a card", "Name ideas are on a card", "NOT DONE: what must be",
		`The title is now "Linie 31".`, "NOT DONE: no title given",
		`The song now goes under "Die Pendler".`, "NOT DONE: no name given",
		`Remembered: "keine Trap-Hi-Hats"`, `Remembered: "kein Saxofon"`, `"kein Saxofon" was excluded already.`, "NOT DONE: nothing to exclude",
		`"kein Autotune" is no longer excluded.`, "NOT DONE: no such exclusion. Excluded are: keine Trap-Hi-Hats; kein Saxofon", "NOT DONE: no exclusion named",
		"Recording started: 8 variant(s)", "already started in this turn",
		"They do NOT count yet", "NOT DONE: a song was already written",
		`NOT DONE: there is no function "dance"`, "NOT DONE: the arguments of change_lyrics",
	} {
		if !strings.Contains(res[i], want) {
			t.Errorf("result %d = %q, want it to contain %q", i, res[i], want)
		}
	}
}

func TestRefusalsOnASongWithNothing(t *testing.T) {
	// The model asks for things in the wrong order; what cannot be done yet is refused in words it can use.
	e := newEnv(t, script(
		does(call(toolChangeLyrics, `{"instruction":"x"}`), call(toolChangeStyle, `{"instruction":"x"}`),
			call(toolSuggestNames, `{"what":"title"}`), call(toolRecord, `{}`), call(toolWriteSong, `{"idea":"Regen"}`)),
		says("Der Song ist geschrieben."),
	))
	s := e.song()
	e.say(s.ID, "ein Lied über Regen")
	th := e.answered(s.ID, store.ItemAssistant, 1)
	if got, want := kinds(th), "user names lyrics style assistant"; got != want {
		t.Fatalf("thread %q, want %q", got, want)
	}
	res := toolResults(e.llm.requests()[1])
	if len(res) != 5 {
		t.Fatalf("results %q", res)
	}
	for i, r := range res[:4] {
		if !strings.HasPrefix(r, "NOT DONE: the song has no") {
			t.Errorf("result %d = %q", i, r)
		}
	}
	if got := e.rec.recordings(); len(got) != 1 || got[0].lyricsID != th.Song.LyricsID {
		t.Errorf("recordings %+v, want the one write_song starts", got)
	}
}

// What the model does before it begins the song is done, not thrown away: an exclusion said with the first
// message holds for the song written right after. Then the model is held to writing it.
func TestFirstTurn_modelDoesSomethingElse(t *testing.T) {
	t.Run("then writes the song", func(t *testing.T) {
		e := newEnv(t, script(
			does(call(toolExclude, `{"text":"kein Autotune"}`)),
			does(call(toolWriteSong, `{"idea":"Etwas mit Regen"}`)),
			says("Text und Stil sind da."),
		))
		s := e.song()
		e.say(s.ID, "Etwas mit Regen, kein Autotune")
		th := e.answered(s.ID, store.ItemAssistant, 1)
		reqs := e.llm.requests()
		if len(reqs) != 3 || reqs[0].ToolChoice != (llmwire.ToolChoice{Mode: llmwire.ToolChoiceRequired}) ||
			reqs[1].ToolChoice != (llmwire.ToolChoice{Mode: llmwire.ToolChoiceFunction, Name: toolWriteSong}) ||
			reqs[2].ToolChoice.Mode != llmwire.ToolChoiceUnset {
			t.Fatalf("model calls %d, held to: %+v", len(reqs), reqs)
		}
		if len(th.Exclusions) != 1 || len(e.studio.drafts) != 1 || !slices.Equal(e.studio.drafts[0].Exclusions, []string{"kein Autotune"}) {
			t.Errorf("exclusions %+v, drafts %+v, want the song written knowing the exclusion", th.Exclusions, e.studio.drafts)
		}
	})

	t.Run("and still does not write it", func(t *testing.T) {
		e := newEnv(t, script(does(call(toolSetTitle, `{"title":"Vorschnell"}`)), says("Wie soll es klingen?")))
		s := e.song()
		e.say(s.ID, "Etwas mit Regen")
		th := e.answered(s.ID, store.ItemAssistant, 1)
		if got, want := kinds(th), "user names lyrics style assistant"; got != want {
			t.Fatalf("thread %q, want %q", got, want)
		}
		// The title the model set stands: the song written after it keeps it.
		if th.Song.Title != "Vorschnell" || len(e.rec.recordings()) != 1 || len(e.llm.requests()) != 2 ||
			th.Items[len(th.Items)-1].Text != sayFirstSong {
			t.Errorf("song %+v, recordings %d, model calls %d", th.Song, len(e.rec.recordings()), len(e.llm.requests()))
		}
	})

	t.Run("asks back", func(t *testing.T) {
		e := newEnv(t, script(says("Wie soll es klingen?")))
		s := e.song()
		e.say(s.ID, "Etwas mit Regen")
		th := e.answered(s.ID, store.ItemAssistant, 1)
		if len(e.studio.drafts) != 1 || len(e.llm.requests()) != 1 || th.Items[len(th.Items)-1].Text != sayFirstSong {
			t.Errorf("drafts %d, model calls %d, thread %q", len(e.studio.drafts), len(e.llm.requests()), kinds(th))
		}
	})
}

func TestRecord_length(t *testing.T) {
	t.Run("style shortened into a version of its own", func(t *testing.T) {
		e := newEnv(t, script(does(call(toolRecord, `{}`)), says("Ich nehme auf.")))
		s := e.song()
		ctx := t.Context()
		body := "[Verse 1]\n" + strings.Repeat("la la la la\n", 310) // about 3700 characters
		l, _ := e.st.AddLyrics(ctx, s.ID, body, "de")
		caption := strings.Repeat("warm analog tape saturation, ", 20) // 580 characters
		st, _ := e.st.AddStyle(ctx, store.Style{SongID: s.ID, Summary: "warm", Caption: caption, BPM: 90})
		if err := errors.Join(e.st.UseLyrics(ctx, s.ID, l.ID), e.st.UseStyle(ctx, s.ID, st.ID)); err != nil {
			t.Fatal(err)
		}
		e.say(s.ID, "nimm auf")
		th := e.answered(s.ID, store.ItemAssistant, 1)
		if len(th.Styles) != 2 || th.Song.StyleID != th.Styles[1].ID {
			t.Fatalf("styles %d, song %+v", len(th.Styles), th.Song)
		}
		short := th.Styles[1]
		if n := len(short.Caption) + len(body); n > studio.Limit || short.Summary != "warm" || short.BPM != 90 {
			t.Errorf("shortened style %+v, %d characters with the text", short, n)
		}
		if got := e.rec.recordings(); len(got) != 1 || got[0] != (recorded{s.ID, l.ID, short.ID, 3}) {
			t.Errorf("recordings %+v", got)
		}
		if th.Lyrics[0].Body != body {
			t.Error("the text was changed")
		}
	})
	t.Run("text too long", func(t *testing.T) {
		e := newEnv(t, script(does(call(toolRecord, `{}`)), says("Der Text ist zu lang, soll ich ihn kürzen?")))
		s := e.song()
		ctx := t.Context()
		l, _ := e.st.AddLyrics(ctx, s.ID, strings.Repeat("x", studio.Limit), "de")
		st, _ := e.st.AddStyle(ctx, store.Style{SongID: s.ID, Summary: "warm", Caption: strings.Repeat("soft piano, ", 20)})
		if err := errors.Join(e.st.UseLyrics(ctx, s.ID, l.ID), e.st.UseStyle(ctx, s.ID, st.ID)); err != nil {
			t.Fatal(err)
		}
		e.say(s.ID, "nimm auf")
		th := e.answered(s.ID, store.ItemAssistant, 1)
		// Nothing was done, but the model says why: that is an answer, not a failure.
		if got, want := kinds(th), "user assistant"; got != want {
			t.Fatalf("thread %q, want %q", got, want)
		}
		if res := toolResults(e.llm.requests()[1]); len(res) != 1 || !strings.Contains(res[0], "too long") {
			t.Errorf("result %q", res)
		}
		if len(e.rec.recordings()) != 0 {
			t.Error("recorded a text that does not fit")
		}
	})
}

func TestFailingTurnLeavesANote(t *testing.T) {
	check := func(t *testing.T, e *env, songID, said, text, fix string) {
		t.Helper()
		th := e.answered(songID, store.ItemNote, 1)
		note := th.Items[len(th.Items)-1]
		if note.Kind != store.ItemNote || note.Text != text {
			t.Errorf("last item %s %q, want the note %q", note.Kind, note.Text, text)
		}
		if got := data(t, note)["fix"]; got != fix {
			t.Errorf("fix %q, want %q", got, fix)
		}
		if len(ofKind(th, store.ItemAssistant)) != 0 {
			t.Error("a failed turn also answered")
		}
		for _, it := range th.Items {
			if strings.Contains(it.Text, "upstream") || strings.Contains(it.Data, "upstream") {
				t.Errorf("the cause leaked into the thread: %+v", it)
			}
		}
		_ = said
	}
	t.Run("the studio fails", func(t *testing.T) {
		e := newEnv(t, script(does(call(toolWriteSong, `{"idea":"x"}`))))
		e.studio.err = errors.New("upstream said no")
		s := e.song()
		before := e.note.count(s.ID)
		e.say(s.ID, "Ein Lied über Regen")
		check(t, e, s.ID, "Ein Lied über Regen", sayFailed, "Ein Lied über Regen")
		if e.note.count(s.ID) < before+2 {
			t.Error("the note was not announced")
		}
		if th := e.thread(s.ID); strings.Contains(th.Items[len(th.Items)-1].Data, "marks") {
			t.Errorf("a message without marks left a note with some: %s", th.Items[len(th.Items)-1].Data)
		}
	})
	t.Run("the model fails", func(t *testing.T) {
		e := newEnv(t, func(context.Context, llmwire.ChatRequest) (*llmwire.ChatResponse, error) {
			return nil, errors.New("upstream 500")
		})
		s := e.song()
		e.say(s.ID, "Ein Lied über Regen")
		check(t, e, s.ID, "Ein Lied über Regen", sayFailed, "Ein Lied über Regen")
		e.st.mu.Lock()
		defer e.st.mu.Unlock()
		if len(e.st.runs) != 0 {
			t.Errorf("a call that failed was recorded: %+v", e.st.runs)
		}
	})
	t.Run("the recorder fails", func(t *testing.T) {
		e := newEnv(t, script(does(call(toolRecord, `{}`))))
		e.rec.err = errors.New("upstream queue down")
		s, _, _ := e.written()
		e.say(s.ID, "nimm auf")
		check(t, e, s.ID, "nimm auf", sayFailed, "nimm auf")
	})
	t.Run("the text is too long", func(t *testing.T) {
		e := newEnv(t, script(does(call(toolChangeLyrics, `{"instruction":"länger"}`))))
		e.studio.err = fmt.Errorf("studio: lyrics-1: %w", studio.ErrLyricsTooLong)
		s, l, _ := e.written()
		e.say(s.ID, "viel länger", api.Mark{Kind: api.MarkLine, Ref: l.ID, Line: 1, Label: "Strophe 1, Zeile 1"})
		// The wish itself is sent again with the length said, and still points at what it pointed at.
		check(t, e, s.ID, "viel länger", sayTooLong, "viel länger"+fixTooLong)
		if th := e.thread(s.ID); !strings.Contains(th.Items[len(th.Items)-1].Data, "marks") {
			t.Errorf("the retry lost the failed message's marks: %s", th.Items[len(th.Items)-1].Data)
		}
	})
	t.Run("the failed message's marks come back with it", func(t *testing.T) {
		e := newEnv(t, script(does(call(toolChangeLyrics, `{"instruction":"anders"}`))))
		e.studio.err = errors.New("upstream said no")
		s, l, _ := e.written()
		marks := []api.Mark{
			{Kind: api.MarkLine, Ref: l.ID, Line: 2, Label: "Strophe 1, Zeile 2"},
			{Kind: api.MarkMoment, Ref: "take1", Seconds: 42, Label: "0:42"},
		}
		e.say(s.ID, "mach das anders", marks...)
		check(t, e, s.ID, "mach das anders", sayFailed, "mach das anders")
		th := e.thread(s.ID)
		var note struct {
			Fix   string
			Marks []api.Mark
		}
		raw := th.Items[len(th.Items)-1].Data
		if err := json.Unmarshal([]byte(raw), &note); err != nil || !slices.Equal(note.Marks, marks) {
			t.Errorf("note data %s (%v), want the marks %+v", raw, err, marks)
		}
	})
	t.Run("a panic", func(t *testing.T) {
		e := newEnv(t, script(does(call(toolWriteSong, `{"idea":"x"}`))))
		e.studio.doPanic = true
		s := e.song()
		e.say(s.ID, "Ein Lied")
		check(t, e, s.ID, "Ein Lied", sayFailed, "Ein Lied")
	})
	t.Run("the model says nothing", func(t *testing.T) {
		e := newEnv(t, script(says("  \n>> Nur ein Vorschlag")))
		s, _, _ := e.written()
		e.say(s.ID, "hm")
		check(t, e, s.ID, "hm", sayFailed, "hm")
	})
}

func TestRoundsAreCapped(t *testing.T) {
	e := newEnv(t, func(context.Context, llmwire.ChatRequest) (*llmwire.ChatResponse, error) {
		return does(call(toolSetTitle, `{"title":"Immer wieder"}`)), nil
	})
	s, _, _ := e.written()
	e.say(s.ID, "nenn es anders")
	th := e.answered(s.ID, store.ItemAssistant, 1)
	if n := len(e.llm.requests()); n != maxRounds {
		t.Errorf("model calls %d, want %d", n, maxRounds)
	}
	last := th.Items[len(th.Items)-1]
	if last.Text != sayDone || fmt.Sprint(data(t, last)["suggestions"]) != "[]" {
		t.Errorf("closing item %q %s", last.Text, last.Data)
	}
}

func TestOneAnswerPerSong(t *testing.T) {
	entered := make(chan string, 8)
	release := make(chan struct{})
	e := newEnv(t, func(ctx context.Context, req llmwire.ChatRequest) (*llmwire.ChatResponse, error) {
		said := asked(req)
		entered <- said
		if said == "erste" {
			select {
			case <-release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return says("Antwort auf " + said), nil
	})
	a, _, _ := e.written()
	b, _, _ := e.written()
	if e.chat.Answering(a.ID) || e.chat.Answering("no such song") {
		t.Error("answering before anything was said")
	}

	e.say(a.ID, "erste")
	if !e.chat.Answering(a.ID) {
		t.Error("not answering right after a message was taken")
	}
	if got := waittest.Recv(t, "the first answer to start", entered); got != "erste" {
		t.Fatalf("started %q", got)
	}
	if !e.chat.Answering(a.ID) || e.chat.Answering(b.ID) {
		t.Errorf("answering: %v for the song being answered, %v for the other", e.chat.Answering(a.ID), e.chat.Answering(b.ID))
	}
	e.say(a.ID, "zweite")
	// Another song is answered meanwhile: answers run, so the second message could have started.
	e.say(b.ID, "andere")
	if got := waittest.Recv(t, "the other song's answer to start", entered); got != "andere" {
		t.Fatalf("started %q: the second message did not wait for the first", got)
	}
	thB := e.answered(b.ID, store.ItemAssistant, 1)
	if thB.Items[len(thB.Items)-1].Text != "Antwort auf andere" {
		t.Errorf("other song: %q", kinds(thB))
	}
	if n := len(e.llm.requests()); n != 2 {
		t.Fatalf("model calls %d, want 2: the second message must wait", n)
	}
	if got := kinds(e.thread(a.ID)); got != "user user" {
		t.Fatalf("thread %q: both messages are stored, none answered", got)
	}
	if !e.chat.Answering(a.ID) || e.chat.Answering(b.ID) {
		t.Errorf("answering: %v for the song with a message waiting, %v for the one that is answered",
			e.chat.Answering(a.ID), e.chat.Answering(b.ID))
	}

	close(release)
	if got := waittest.Recv(t, "the second answer to start", entered); got != "zweite" {
		t.Fatalf("started %q", got)
	}
	th := e.answered(a.ID, store.ItemAssistant, 2)
	if got, want := kinds(th), "user user assistant assistant"; got != want {
		t.Fatalf("thread %q, want %q", got, want)
	}
	if th.Items[2].Text != "Antwort auf erste" || th.Items[3].Text != "Antwort auf zweite" {
		t.Errorf("answers %q, %q", th.Items[2].Text, th.Items[3].Text)
	}
	reqs := e.llm.requests()
	// The first answer was written without the message that arrived after its own.
	for _, m := range reqs[0].Messages {
		// The rules are no part of the conversation, and have the word in an example.
		if m.Role != llmwire.RoleSystem && strings.Contains(m.Text, "zweite") {
			t.Errorf("the first answer saw the later message: %q", m.Text)
		}
	}
	// The second was written knowing the first exchange.
	second := reqs[2].Messages
	if len(second) != 4 || second[1].Text != "erste" || second[2].Text != "Antwort auf erste" || asked(reqs[2]) != "zweite" {
		t.Errorf("second request: %+v", second)
	}
	// The lines are gone once nothing waits.
	waittest.For(t, "the lines to be dropped", func() bool {
		e.chat.mu.Lock()
		defer e.chat.mu.Unlock()
		return len(e.chat.lines) == 0
	})
	if e.chat.Answering(a.ID) {
		t.Error("answering after every message was answered")
	}
}

// A watcher reads the thread whenever it is told of a change. What it reads last must be the truth: told of the
// message it finds the song being answered, and it is told again once it no longer is.
func TestAnswering_asWatchersReadIt(t *testing.T) {
	e := newEnv(t, script(says("Gern.")))
	s, _, _ := e.written()
	e.note.mu.Lock()
	e.note.on = e.chat.Answering
	e.note.mu.Unlock()

	e.say(s.ID, "hallo")
	e.answered(s.ID, store.ItemAssistant, 1)
	waittest.For(t, "a change after which the song is no longer being answered", func() bool {
		reads := e.note.reads()
		return len(reads) > 0 && !reads[len(reads)-1]
	})
	reads := e.note.reads()
	// The message, the answer, the end: at least these three were announced.
	if len(reads) < 3 || !reads[0] || !reads[1] {
		t.Errorf("a watcher read answering as %v, want true from the message on and false only at the end", reads)
	}
	if e.chat.Answering(s.ID) {
		t.Error("still answering")
	}
}

// Cancel is what the HTTP layer calls before it deletes a song: when it returns, the answer must be over, its
// note written, and nothing of it may follow.
func TestCancel_returnsOnceTheAnswerHasEnded(t *testing.T) {
	entered := make(chan struct{}, 1)
	stopped := make(chan struct{})
	release := make(chan struct{})
	e := newEnv(t, func(ctx context.Context, _ llmwire.ChatRequest) (*llmwire.ChatResponse, error) {
		entered <- struct{}{}
		<-ctx.Done()
		close(stopped)
		<-release // the answer takes its time to end
		return nil, ctx.Err()
	})
	// Registered after the env's own cleanup, so it runs before it: a failed test must not leave the answer held.
	free := sync.OnceFunc(func() { close(release) })
	t.Cleanup(free)

	s, _, _ := e.written()
	e.say(s.ID, "erste")
	waittest.Recv(t, "the answer to start", entered)
	e.say(s.ID, "zweite")

	type seen struct {
		kinds     string
		answering bool
		err       error
	}
	returned := make(chan seen, 2)
	for range 2 { // twice at once: both wait for the same answer
		go func() {
			e.chat.Cancel(s.ID)
			th, err := e.st.Thread(context.Background(), s.ID)
			returned <- seen{kinds(th), e.chat.Answering(s.ID), err}
		}()
	}
	// The answer's context has ended, so a Cancel that only stops and does not wait could have returned by now.
	waittest.Done(t, "the answer to be stopped", stopped)
	select {
	case got := <-returned:
		t.Fatalf("Cancel returned while the answer was still ending (thread %q)", got.kinds)
	default:
	}
	if !e.chat.Answering(s.ID) {
		t.Error("not answering while the answer is still ending")
	}

	free()
	for range 2 {
		got := waittest.Recv(t, "Cancel to return", returned)
		if got.err != nil || got.kinds != "user user note" || got.answering {
			t.Errorf("when Cancel returned: thread %q, answering %v, err %v; want the note written and nothing answering",
				got.kinds, got.answering, got.err)
		}
	}
	e.chat.Cancel(s.ID) // nothing runs any more

	waittest.For(t, "the line to be dropped", func() bool {
		e.chat.mu.Lock()
		defer e.chat.mu.Unlock()
		return len(e.chat.lines) == 0
	})
	// The message that waited could have been answered now; it was dropped with the stop.
	if n := len(e.llm.requests()); n != 1 {
		t.Errorf("model calls %d, want 1: nothing may be answered after the stop", n)
	}
	if got := kinds(e.thread(s.ID)); got != "user user note" {
		t.Errorf("thread %q after the stop", got)
	}
}

// A function in flight is abandoned through the answer's context, so Cancel does not wait for it to finish.
func TestCancel_abandonsAFunctionInFlight(t *testing.T) {
	e := newEnv(t, script(does(call(toolRecord, `{}`))))
	entered := make(chan struct{})
	rec := &blockingRecorder{entered: entered}
	e.chat.rec = rec
	s, _, _ := e.written()
	e.say(s.ID, "nimm auf")
	waittest.Done(t, "the recording to be asked for", entered)

	e.chat.Cancel(s.ID)
	// Cancel returned, so all of this holds now, without waiting for it.
	th := e.thread(s.ID)
	if got, want := kinds(th), "user note"; got != want {
		t.Fatalf("thread %q, want %q", got, want)
	}
	if th.Items[1].Text != sayStopped || e.chat.Answering(s.ID) {
		t.Errorf("note %q, answering %v", th.Items[1].Text, e.chat.Answering(s.ID))
	}
	if !rec.abandoned.Load() {
		t.Error("the function in flight was not ended through its context")
	}
}

// blockingRecorder never records: it holds the call until its context ends.
type blockingRecorder struct {
	fakeRecorder
	entered   chan struct{}
	abandoned atomic.Bool
}

func (r *blockingRecorder) Record(ctx context.Context, _, _, _ string, _ int) (string, error) {
	close(r.entered)
	<-ctx.Done()
	r.abandoned.Store(true)
	return "", ctx.Err()
}

func TestCancel_duringShutdown(t *testing.T) {
	entered := make(chan struct{}, 1)
	e := newEnv(t, func(ctx context.Context, _ llmwire.ChatRequest) (*llmwire.ChatResponse, error) {
		entered <- struct{}{}
		<-ctx.Done()
		return nil, ctx.Err()
	})
	s, _, _ := e.written()
	e.say(s.ID, "hallo")
	waittest.Recv(t, "the answer to start", entered)

	// Shutdown waits for the answer, which only a stop ends.
	done := make(chan error, 1)
	go func() { done <- e.chat.Shutdown(waittest.Context(t)) }()
	waittest.For(t, "Shutdown to take no more messages", func() bool {
		e.chat.mu.Lock()
		defer e.chat.mu.Unlock()
		return e.chat.closed
	})
	e.chat.Cancel(s.ID)
	if got, want := kinds(e.thread(s.ID)), "user note"; got != want {
		t.Errorf("thread %q when Cancel returned, want %q", got, want)
	}
	if err := waittest.Recv(t, "Shutdown to return", done); err != nil {
		t.Errorf("Shutdown: %v", err)
	}
	e.chat.Cancel(s.ID) // after Shutdown: nothing to stop, nothing to wait for
	if e.chat.Answering(s.ID) {
		t.Error("answering after Shutdown")
	}
}

func TestCancel(t *testing.T) {
	entered := make(chan string, 8)
	e := newEnv(t, func(ctx context.Context, req llmwire.ChatRequest) (*llmwire.ChatResponse, error) {
		said := asked(req)
		entered <- said
		if said == "erste" {
			<-ctx.Done()
			return nil, ctx.Err()
		}
		return says("Antwort auf " + said), nil
	})
	e.chat.Cancel("no such song") // nothing to stop

	s, _, _ := e.written()
	e.say(s.ID, "erste")
	waittest.Recv(t, "the answer to start", entered)
	e.say(s.ID, "zweite")
	e.chat.Cancel(s.ID)

	th := e.answered(s.ID, store.ItemNote, 1)
	if got, want := kinds(th), "user user note"; got != want {
		t.Fatalf("thread %q, want %q", got, want)
	}
	if note := th.Items[2]; note.Text != sayStopped || data(t, note)["fix"] != "erste" {
		t.Errorf("note %q %s", note.Text, note.Data)
	}

	// The message that waited was dropped with the stop: the next one is answered, and it is the second call.
	e.say(s.ID, "dritte")
	if got := waittest.Recv(t, "the next answer to start", entered); got != "dritte" {
		t.Fatalf("started %q after the stop, want the new message", got)
	}
	th = e.answered(s.ID, store.ItemAssistant, 1)
	if got, want := kinds(th), "user user note user assistant"; got != want {
		t.Fatalf("thread %q, want %q", got, want)
	}
	if n := len(e.llm.requests()); n != 2 {
		t.Errorf("model calls %d, want 2", n)
	}
}

func TestShutdown(t *testing.T) {
	t.Run("waits for the answer", func(t *testing.T) {
		entered := make(chan struct{}, 1)
		release := make(chan struct{})
		e := newEnv(t, func(ctx context.Context, _ llmwire.ChatRequest) (*llmwire.ChatResponse, error) {
			entered <- struct{}{}
			select {
			case <-release:
				return says("Fertig."), nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		})
		s, _, _ := e.written()
		e.say(s.ID, "hallo")
		waittest.Recv(t, "the answer to start", entered)

		done := make(chan error, 1)
		go func() { done <- e.chat.Shutdown(waittest.Context(t)) }()
		close(release)
		if err := waittest.Recv(t, "Shutdown to return", done); err != nil {
			t.Fatalf("Shutdown: %v", err)
		}
		// Shutdown returned, so the answer is in the thread now, without waiting for it.
		if got, want := kinds(e.thread(s.ID)), "user assistant"; got != want {
			t.Errorf("thread %q after Shutdown, want %q", got, want)
		}
		if err := e.chat.Say(t.Context(), s.ID, api.Message{Text: "noch da?"}); !errors.Is(err, ErrClosed) {
			t.Errorf("Say after Shutdown: %v, want ErrClosed", err)
		}
		if got := kinds(e.thread(s.ID)); got != "user assistant" {
			t.Errorf("a refused message was stored: %q", got)
		}
	})
	t.Run("stops what does not end in time", func(t *testing.T) {
		entered := make(chan struct{}, 1)
		e := newEnv(t, func(ctx context.Context, _ llmwire.ChatRequest) (*llmwire.ChatResponse, error) {
			entered <- struct{}{}
			<-ctx.Done()
			return nil, ctx.Err()
		})
		s, _, _ := e.written()
		e.say(s.ID, "hallo")
		waittest.Recv(t, "the answer to start", entered)
		e.say(s.ID, "und noch was")

		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if err := e.chat.Shutdown(ctx); !errors.Is(err, context.Canceled) {
			t.Fatalf("Shutdown: %v, want context.Canceled", err)
		}
		th := e.thread(s.ID)
		if got, want := kinds(th), "user user note"; got != want {
			t.Fatalf("thread %q, want %q", got, want)
		}
		if th.Items[2].Text != sayStopped {
			t.Errorf("note %q", th.Items[2].Text)
		}
	})
}

func TestSay_refused(t *testing.T) {
	e := newEnv(t, script())
	s := e.song()
	if err := e.chat.Say(t.Context(), s.ID, api.Message{Text: " \n "}); !errors.Is(err, ErrEmpty) {
		t.Errorf("empty message: %v", err)
	}
	if err := e.chat.Say(t.Context(), "nope", api.Message{Text: "hallo"}); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("unknown song: %v", err)
	}
	if got := kinds(e.thread(s.ID)); got != "" {
		t.Errorf("thread %q", got)
	}
	if n := len(e.llm.requests()); n != 0 {
		t.Errorf("model calls %d", n)
	}
}

func TestStand(t *testing.T) {
	song := store.Song{ID: "s", Title: "Komm heim", Artist: "Die Pendler", LyricsID: "l1", StyleID: "st1", TakeID: "t1"}
	th := store.Thread{
		Song:   song,
		Lyrics: []store.Lyrics{{ID: "l1", Body: "[Verse 1]\na"}, {ID: "l2", Body: "[Verse 1]\nb"}},
		Styles: []store.Style{{ID: "st1", Summary: "eher langsam"}},
		Recordings: []store.Recording{
			{ID: "r1", LyricsID: "l0", StyleID: "st1", Status: store.RecordingDone, Takes: []store.Take{{ID: "t1"}}},
			{ID: "r2", LyricsID: "l1", StyleID: "st1", Status: store.RecordingRunning},
		},
		Exclusions: []store.Exclusion{{Text: "kein Autotune", SongID: "s"}, {Text: "kein Banjo"}},
	}
	got := stand(th, around{})
	for _, want := range []string{
		"<song>\nTitle: Komm heim\nArtist: Die Pendler\n", "Text that counts: \n[Verse 1]\na\n",
		"Newer text version: proposed, not taken over\n", "Style that counts: eher langsam\n",
		"Latest recording: running, made from the text and style that count\n",
		"Recording the person chose: no longer matches the text or style that count\n",
		"Never in this song: kein Autotune; kein Banjo (all songs)\n</song>",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("stand lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "Newer style version") {
		t.Errorf("a newer style where there is none:\n%s", got)
	}

	got = stand(store.Thread{Song: store.Song{ID: "s"}, Lyrics: []store.Lyrics{{ID: "l1"}}}, around{})
	for _, want := range []string{"Title: none yet", "Text that counts: none taken over yet", "Style that counts: none yet", "Recordings: none yet", "Never in this song: none yet",
		"Album: none yet\n", "Cover: none yet\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("stand lacks %q:\n%s", want, got)
		}
	}
	for _, not := range []string{"Artist's profile", "Style sheets", "Style sheets kept", "Newer cover"} {
		if strings.Contains(got, not) {
			t.Errorf("stand says %q where there is none:\n%s", not, got)
		}
	}
}

func TestStand_coverSheetsAndArtist(t *testing.T) {
	song := store.Song{ID: "s", Title: "Linie 31", Artist: "Die Pendler", Album: "Erste Platte", CoverID: "c1"}
	th := store.Thread{
		Song: song,
		Covers: []store.Cover{
			{ID: "c0", Status: store.CoverFailed},
			{ID: "c1", Status: store.CoverDone, Summary: "Ein Bus im Regen.", Lettering: "Komm heim"},
			{ID: "c2", Status: store.CoverDone, Summary: "Eine Haltestelle."},
			{ID: "c3", Status: store.CoverCancelled},
		},
		Sheets: []store.Sheet{{ID: "sh1", Name: "Nachtzug nach Chur"}},
	}
	ar := around{
		artist: store.Artist{Sound: "Rauer Gesang,\nviel Gitarre.", Look: strings.Repeat("blau ", 60), Proven: "Refrain mit Chor"},
		kept:   []store.Sheet{{ID: "sh9", Name: "Mein Sommerstil", Traits: "must not be shown"}},
	}
	got := stand(th, ar)
	for _, want := range []string{
		"Album: Erste Platte\n",
		"Artist's profile: sound: Rauer Gesang, viel Gitarre.; look: blau blau",
		"…; has worked: Refrain mit Chor\n",
		`Cover that counts: Ein Bus im Regen.; it spells "Komm heim", which is not the title` + "\n",
		"Newer cover: proposed, not taken over: Eine Haltestelle.\n",
		`Style sheets looked up here: "Nachtzug nach Chur" (sheet id sh1)` + "\n",
		`Style sheets kept from other songs: "Mein Sommerstil"` + "\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("stand lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "must not be shown") || strings.Contains(got, "lyrics:") {
		t.Errorf("stand shows a saved sheet's traits or an empty part of the profile:\n%s", got)
	}

	// The title and the lettering agree but for case; a cover in the making is said to be.
	th.Song.Title = "KOMM HEIM"
	th.Covers = append(th.Covers, store.Cover{ID: "c4", Status: store.CoverRunning})
	got = stand(th, around{})
	if !strings.Contains(got, `it spells "Komm heim"`+"\n") || !strings.Contains(got, "Newer cover: being made\n") {
		t.Errorf("stand:\n%s", got)
	}
	th.Song.CoverID = ""
	if got = stand(th, around{}); !strings.Contains(got, "Cover: being made\n") {
		t.Errorf("stand:\n%s", got)
	}
	th.Covers = th.Covers[:3]
	if got = stand(th, around{}); !strings.Contains(got, "Cover: none taken over yet\n") {
		t.Errorf("stand:\n%s", got)
	}
}

func TestSplitAnswer(t *testing.T) {
	text, sug := splitAnswer("  Erste Zeile.\nZweite   Zeile.\n\n>> Eins\n>>\"Zwei\"\n>> " + strings.Repeat("x", 61) + "\n>> eins\n>> Drei\n>> Vier\n")
	if text != "Erste Zeile. Zweite Zeile." {
		t.Errorf("text %q", text)
	}
	if !slices.Equal(sug, []string{"Eins", "Zwei", "Drei"}) {
		t.Errorf("suggestions %q", sug)
	}
	if text, sug := splitAnswer(""); text != "" || sug == nil || len(sug) != 0 {
		t.Errorf("empty answer: %q %v", text, sug)
	}
}

func TestHistory(t *testing.T) {
	var th store.Thread
	add := func(kind, text string) store.Item {
		it := store.Item{Seq: len(th.Items) + 1, Kind: kind, Text: text}
		th.Items = append(th.Items, it)
		return it
	}
	for i := range 15 {
		add(store.ItemUser, fmt.Sprintf("frage %d", i))
		add(store.ItemLyrics, "")
		add(store.ItemAssistant, fmt.Sprintf("antwort %d", i))
	}
	add(store.ItemUser, "ohne antwort")
	add(store.ItemNote, "Das habe ich angehalten.")
	add(store.ItemUser, "nochmal")
	cur := add(store.ItemUser, "jetzt")
	add(store.ItemUser, "später")
	add(store.ItemAssistant, "antwort auf früheres")

	msgs := history(th, cur)
	if len(msgs) != historyTexts {
		t.Fatalf("history has %d messages, want %d", len(msgs), historyTexts)
	}
	last, before := msgs[len(msgs)-1], msgs[len(msgs)-2]
	if last.Role != llmwire.RoleAssistant || last.Text != "antwort auf früheres" {
		t.Errorf("last %+v", last)
	}
	if before.Role != llmwire.RoleUser || before.Text != "ohne antwort\n\nnochmal" {
		t.Errorf("two messages in a row from the user: %+v", before)
	}
	for _, m := range msgs {
		if strings.Contains(m.Text, "jetzt") || strings.Contains(m.Text, "später") || strings.Contains(m.Text, "angehalten") {
			t.Errorf("history holds %q", m.Text)
		}
	}
}
