// Package studio writes what a song is made of: lyrics, how it sounds, and names. It turns plain wishes into the
// two texts and the values the music model takes, and holds every answer of the language model to that model's
// rules in code, because a prompt alone guarantees nothing.
//
// It has no HTTP and keeps nothing itself; the only thing it stores is a record of each language-model call.
package studio

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/trick77/toolkit/llmwire"

	"github.com/trick77/jamsession/backend/internal/store"
)

// LLM is the language model. *llmwire.Client is one.
type LLM interface {
	Chat(ctx context.Context, req llmwire.ChatRequest) (*llmwire.ChatResponse, []llmwire.Warning, error)
}

// Runs records language-model calls. *store.Store is one.
type Runs interface {
	AddRun(ctx context.Context, r store.Run) error
}

// RoleWrite is the role under which the studio's calls are recorded.
const RoleWrite = "write"

// Name kinds for SuggestNames.
const (
	NameTitle  = "title"
	NameArtist = "artist"
)

// answerTokens caps what the model may answer: a full draft is about 1500 tokens, twice that leaves room for a
// wordy language.
const answerTokens = 4000

// Studio writes songs through one language model.
type Studio struct {
	llm   LLM
	model string
	runs  Runs
	log   *slog.Logger
	now   func() time.Time
}

// New builds a Studio that writes with the model of that registry id and records its calls in runs.
func New(llm LLM, model string, runs Runs, log *slog.Logger) *Studio {
	if log == nil {
		log = slog.Default()
	}
	return &Studio{llm: llm, model: model, runs: runs, log: log, now: time.Now}
}

// DraftRequest asks for a whole song.
type DraftRequest struct {
	// SongID is the song the calls are recorded under.
	SongID string
	// Idea is what the song should be; Said is the person's message word for word, where the idea was retold.
	Idea string
	Said string
	// Taken are titles other songs already have.
	Taken []string
	// Exclusions are things the song must never have, in the person's words.
	Exclusions []string
}

// Draft is a song as first written. Style carries Summary, Caption, BPM, Keyscale, Beats and Seconds; the rest of
// it is the caller's.
type Draft struct {
	// Titles are up to three, the obvious one first.
	Titles   []string
	Lyrics   string
	Language string
	Style    store.Style
}

// LyricsRequest asks for the lyrics to be rewritten.
type LyricsRequest struct {
	SongID      string
	Lyrics      string
	Language    string
	Instruction string
	// Lines are the marked lines the instruction is about, counted over the sung lines from 1; none for the whole
	// text.
	Lines []int
	// Style is how the song sounds, so the words keep fitting it.
	Style      store.Style
	Exclusions []string
}

// Lyrics are rewritten lyrics.
type Lyrics struct {
	Body     string
	Language string
}

// StyleRequest asks for the sound to be changed.
type StyleRequest struct {
	SongID      string
	Style       store.Style
	Instruction string
	// Lyrics are the words the style goes with, for context and for the length both may have together.
	Lyrics     string
	Exclusions []string
}

// NamesRequest asks for names.
type NamesRequest struct {
	SongID string
	// What is NameTitle or NameArtist.
	What        string
	Lyrics      string
	Language    string
	Style       store.Style
	Instruction string
	// Taken are names in use and names already suggested.
	Taken []string
}

// Draft writes a song from an idea: title ideas, lyrics and style.
func (s *Studio) Draft(ctx context.Context, req DraftRequest) (Draft, error) {
	if strings.TrimSpace(req.Idea) == "" && strings.TrimSpace(req.Said) == "" {
		return Draft{}, errors.New("studio: no idea to write from")
	}
	var out Draft
	err := s.ask(ctx, req.SongID, PromptDraft, draftSystem, draftUser(req), func(raw string, last bool) error {
		var a struct {
			Titles   []string `json:"titles"`
			Language string   `json:"language"`
			Lyrics   text     `json:"lyrics"`
			styleAnswer
		}
		if err := decode(raw, &a); err != nil {
			return err
		}
		avoid := avoidTerms(req.Exclusions, a.Avoid)
		lyrics, err := checkLyrics(string(a.Lyrics), avoid)
		if err != nil {
			return err
		}
		style, err := a.style(lyrics, avoid, last)
		if err != nil {
			return err
		}
		out = Draft{
			Titles:   cleanNames(a.Titles, req.Taken, 3),
			Lyrics:   lyrics,
			Language: cleanLanguage(a.Language),
			Style:    style,
		}
		return nil
	})
	return out, err
}

// RewriteLyrics changes the lyrics as instructed and keeps the rest of them word for word.
func (s *Studio) RewriteLyrics(ctx context.Context, req LyricsRequest) (Lyrics, error) {
	if strings.TrimSpace(req.Lyrics) == "" {
		return Lyrics{}, errors.New("studio: no lyrics to rewrite")
	}
	var out Lyrics
	err := s.ask(ctx, req.SongID, PromptLyrics, lyricsSystem, lyricsUser(req), func(raw string, _ bool) error {
		var a struct {
			Lyrics   text   `json:"lyrics"`
			Language string `json:"language"`
		}
		if err := decode(raw, &a); err != nil {
			return err
		}
		lyrics, err := checkLyrics(string(a.Lyrics), avoidTerms(req.Exclusions, nil))
		if err != nil {
			return err
		}
		out = Lyrics{Body: lyrics, Language: cleanLanguage(a.Language)}
		if out.Language == "" {
			out.Language = cleanLanguage(req.Language)
		}
		return nil
	})
	return out, err
}

// ChangeStyle changes how the song sounds as instructed and keeps what was not asked to change.
func (s *Studio) ChangeStyle(ctx context.Context, req StyleRequest) (store.Style, error) {
	var out store.Style
	err := s.ask(ctx, req.SongID, PromptStyle, styleSystem, styleUser(req), func(raw string, last bool) error {
		var a styleAnswer
		if err := decode(raw, &a); err != nil {
			return err
		}
		style, err := a.style(req.Lyrics, avoidTerms(req.Exclusions, a.Avoid), last)
		if err != nil {
			return err
		}
		out = style
		return nil
	})
	return out, err
}

// SuggestNames suggests up to three titles or artist names, none of them taken.
func (s *Studio) SuggestNames(ctx context.Context, req NamesRequest) ([]string, error) {
	if req.What != NameTitle && req.What != NameArtist {
		return nil, fmt.Errorf("studio: cannot name a %q", req.What)
	}
	var out []string
	err := s.ask(ctx, req.SongID, PromptNames, namesSystem, namesUser(req), func(raw string, _ bool) error {
		var a struct {
			Names []string `json:"names"`
		}
		if err := decode(raw, &a); err != nil {
			return err
		}
		if out = cleanNames(a.Names, req.Taken, 3); len(out) == 0 {
			return errors.New("every name is empty or already taken; give three new ones")
		}
		return nil
	})
	return out, err
}

// styleAnswer is a style as the model answers it.
type styleAnswer struct {
	Summary  string   `json:"summary"`
	Caption  string   `json:"caption"`
	BPM      number   `json:"bpm"`
	Keyscale string   `json:"keyscale"`
	Beats    number   `json:"beats"`
	Seconds  number   `json:"seconds"`
	Avoid    []string `json:"avoid"`
}

// style checks the answer and makes it fit beside the lyrics. A caption that names something excluded, or rules
// anything out in words, is sent back once; on the last try the offending phrases are cut instead.
func (a styleAnswer) style(lyrics string, avoid []string, last bool) (store.Style, error) {
	caption, named := cleanCaption(a.Caption)
	if bad := unwantedPhrases(caption, avoid); len(bad) > 0 {
		if !last {
			return store.Style{}, fmt.Errorf("the caption rules things out or names something excluded (%s); "+
				"describe the positive opposite instead and do not name the excluded thing",
				strings.Join(bad, "; "))
		}
		caption = dropUnwanted(caption, avoid)
	}
	if utf8.RuneCountInString(caption) < 20 {
		return store.Style{}, errors.New("the caption is missing or says too little")
	}
	caption, err := Fit(caption, lyrics)
	if err != nil {
		return store.Style{}, err
	}
	summary := swiss(oneLine(stripPictographs(a.Summary)))
	if summary == "" {
		return store.Style{}, errors.New("the summary is missing")
	}
	bpm := cleanBPM(int(a.BPM))
	if bpm == 0 {
		bpm = cleanBPM(named) // a tempo written into the caption was meant as a value
	}
	return store.Style{
		Summary:  summary,
		Caption:  caption,
		BPM:      bpm,
		Keyscale: cleanKeyscale(a.Keyscale),
		Beats:    cleanBeats(int(a.Beats)),
		Seconds:  cleanSeconds(int(a.Seconds)),
	}, nil
}

// checkLyrics lays the lyrics out and refuses what the music model would not sing as a song.
func checkLyrics(raw string, avoid []string) (string, error) {
	lyrics := formatLyrics(raw, avoid)
	if lyrics == "" {
		return "", errors.New("the lyrics are missing")
	}
	if !hasSection(lyrics) {
		return "", errors.New("the lyrics have no section tags; open every section with a tag such as [Verse 1] on its own line")
	}
	if utf8.RuneCountInString(lyrics) > Limit-captionFloor {
		return "", ErrLyricsTooLong
	}
	return lyrics, nil
}

// ask sends one request and hands the answer to check. An answer check refuses is sent back once with the
// reason; check learns through last that no further try follows. Every call is recorded.
func (s *Studio) ask(ctx context.Context, songID, prompt, system, user string, check func(raw string, last bool) error) error {
	msgs := []llmwire.Message{llmwire.System(system), llmwire.User(user)}
	const tries = 2
	for try := 1; ; try++ {
		resp, err := s.call(ctx, songID, prompt, msgs)
		if err != nil {
			return fmt.Errorf("studio: %s: %w", prompt, err)
		}
		err = check(resp.Content, try == tries)
		if err == nil {
			return nil
		}
		if try == tries {
			return fmt.Errorf("studio: %s: answer not usable: %w", prompt, err)
		}
		s.log.WarnContext(ctx, "studio: answer sent back", "prompt", prompt, "song", songID, "reason", err.Error())
		reason := err.Error()
		if errors.Is(err, ErrLyricsTooLong) {
			reason = "the lyrics are too long; write fewer or shorter sections, at most 2800 characters"
		}
		msgs = append(msgs, resp.Assistant(), llmwire.User("That answer cannot be used: "+reason+
			".\nAnswer again with ONLY the complete, corrected JSON object."))
	}
}

// call makes one request and records it.
func (s *Studio) call(ctx context.Context, songID, prompt string, msgs []llmwire.Message) (*llmwire.ChatResponse, error) {
	limit := answerTokens
	start := s.now()
	resp, _, err := s.llm.Chat(ctx, llmwire.ChatRequest{
		Model:           s.model,
		Messages:        msgs,
		Reasoning:       llmwire.ReasoningBalanced(),
		MaxAnswerTokens: &limit,
		ResponseFormat:  llmwire.ResponseFormat{Kind: llmwire.FormatJSONObject},
		// A model without JSON mode still answers: the prompt asks for JSON and the answer is extracted.
		BestEffort: true,
	})
	if err != nil {
		return nil, err
	}
	run := store.Run{
		SongID:       songID,
		Role:         RoleWrite,
		Model:        s.model,
		Prompt:       prompt,
		InputTokens:  int(llmwire.Tokens(resp.Usage.Input.Total)),
		OutputTokens: int(llmwire.Tokens(resp.Usage.Output.Total)),
		CostNanoUSD:  resp.Usage.Cost.NanoUSD,
		Millis:       s.now().Sub(start).Milliseconds(),
	}
	// The call is paid for even when the turn was stopped meanwhile.
	if err := s.runs.AddRun(context.WithoutCancel(ctx), run); err != nil {
		s.log.ErrorContext(ctx, "studio: recording the call", "prompt", prompt, "song", songID, "err", err)
	}
	return resp, nil
}
