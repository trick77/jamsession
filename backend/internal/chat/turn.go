package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/trick77/toolkit/llmwire"

	"github.com/trick77/jamsession/backend/internal/api"
	"github.com/trick77/jamsession/backend/internal/store"
)

const (
	// maxRounds caps how often the model may act before it has to answer. A long wish (exclude, change the
	// style, rename, record) takes four.
	maxRounds = 6
	// historyTexts is how much of the conversation the model sees again; the song as it stands carries the rest.
	historyTexts = 20
	// answerTokens caps the model's own words: two sentences and three suggestions, or a function call.
	answerTokens = 700
)

// turn is one answer being written.
type turn struct {
	c      *Chat
	ctx    context.Context
	songID string
	job    job

	// acted is set once a function changed something, wrote is set by write_song, recorded by a recording
	// started (whole or from a point on), painted by a cover started: each of the latter three happens once per
	// turn at most.
	acted    bool
	wrote    bool
	recorded bool
	painted  bool
}

// keptShown is how many references the model is shown by name: those used last. The others are still found when
// the person names them.
const keptShown = 30

// around is what the model is shown beside the thread: the song's artist, where their profile says anything, and
// the references that are kept, those used last first.
type around struct {
	artist store.Artist
	kept   []store.Sheet
	// arriving says that a tune is being dropped on the song right now.
	arriving bool
}

// around reads what stands beside the thread.
func (t *turn) around(th store.Thread) (around, error) {
	artist, err := t.artist(th)
	if err != nil {
		return around{}, err
	}
	kept, err := t.kept()
	if err != nil {
		return around{}, err
	}
	return around{artist: artist, kept: kept, arriving: t.c.tunes.Expected(t.songID)}, nil
}

// kept lists the references a sound can be written from, those used last first, at most keptShown.
func (t *turn) kept() ([]store.Sheet, error) {
	all, err := t.c.store.Sheets(t.ctx)
	if err != nil {
		return nil, err
	}
	var kept []store.Sheet
	for _, sh := range all {
		if sh.Traits != "" && len(kept) < keptShown {
			kept = append(kept, sh)
		}
	}
	return kept, nil
}

// artist is the artist the song goes under; the zero artist for a song without one.
func (t *turn) artist(th store.Thread) (store.Artist, error) {
	if th.Song.ArtistID == "" {
		return store.Artist{}, nil
	}
	a, err := t.c.store.Artist(t.ctx, th.Song.ArtistID)
	if errors.Is(err, store.ErrNotFound) {
		return store.Artist{}, nil
	}
	return a, err
}

// turn answers one message: it shows the model the song and the conversation, runs what the model asks for, and
// writes the model's closing words into the thread.
func (c *Chat) turn(ctx context.Context, songID string, j job) error {
	th, err := c.store.Thread(ctx, songID)
	if err != nil {
		return err
	}
	t := &turn{c: c, ctx: ctx, songID: songID, job: j}
	ar, err := t.around(th)
	if err != nil {
		return err
	}
	// A song with nothing written is heard first: the model is held to writing it.
	begun := len(th.Lyrics) > 0 || len(th.Styles) > 0

	msgs := append([]llmwire.Message{llmwire.System(system)}, history(th, j.item)...)
	msgs = append(msgs, llmwire.User(lastMessage(th, ar, j)))

	for round := range maxRounds {
		if err := ctx.Err(); err != nil {
			return err
		}
		limit := answerTokens
		req := llmwire.ChatRequest{
			Model:           c.model,
			Messages:        msgs,
			Tools:           tools,
			Reasoning:       llmwire.ReasoningMinimal(),
			MaxAnswerTokens: &limit,
			// A model that cannot be held to one function is asked as it can be; write_song then runs anyway.
			BestEffort: true,
		}
		switch {
		case begun:
		case round == 0:
			// Some function, not one by name: a song begins with write_song or, when the words of a song that
			// exists are wanted, with look_up_lyrics; an exclusion or a look-up of the sound may come before.
			req.ToolChoice = llmwire.ToolChoice{Mode: llmwire.ToolChoiceRequired}
		default:
			// What came before is done and the song is still not begun: now it is written.
			req.ToolChoice = llmwire.ToolChoice{Mode: llmwire.ToolChoiceFunction, Name: toolWriteSong}
		}
		resp, err := c.call(ctx, songID, req)
		if err != nil {
			return err
		}
		begun = begun || slices.ContainsFunc(resp.ToolCalls, func(tc llmwire.ToolCall) bool {
			return tc.Name == toolWriteSong || tc.Name == toolLookUpLyrics
		})
		if !begun && (round > 0 || len(resp.ToolCalls) == 0) {
			// The model asked back or keeps doing something else. The person hears a song first all the same;
			// what the model said instead is not shown.
			if _, err := t.writeSong(writeSongArgs{Idea: j.msg.Text}); err != nil {
				return err
			}
			return t.say(sayFirstSong)
		}
		if len(resp.ToolCalls) == 0 {
			return t.say(resp.Content)
		}
		msgs = append(msgs, resp.Assistant())
		for _, call := range resp.ToolCalls {
			if err := ctx.Err(); err != nil {
				return err
			}
			out, err := t.run(call)
			if err != nil {
				return fmt.Errorf("%s: %w", call.Name, err)
			}
			msgs = append(msgs, llmwire.ToolResult(call.ID, out))
		}
	}
	// The model kept acting to the last round; what it did stands, and the thread still gets its closing line.
	return t.say("")
}

// say writes the model's closing words and its suggestions into the thread.
func (t *turn) say(raw string) error {
	text, suggestions := splitAnswer(raw)
	if text == "" {
		if !t.acted {
			return errors.New("chat: the model said nothing and did nothing")
		}
		text = sayDone
	}
	data, err := json.Marshal(map[string][]string{"suggestions": suggestions})
	if err != nil {
		return err
	}
	return t.add(store.Item{Kind: store.ItemAssistant, Text: text, Data: string(data)})
}

// add appends an item to the thread and tells whoever watches.
func (t *turn) add(it store.Item) error {
	it.SongID = t.songID
	if _, err := t.c.store.AddItem(t.ctx, it); err != nil {
		return err
	}
	t.changed()
	return nil
}

// changed marks that the turn changed the song and tells whoever watches.
func (t *turn) changed() {
	t.acted = true
	t.c.notify.Changed(t.songID)
}

// call asks the conversation model once and records the call.
func (c *Chat) call(ctx context.Context, songID string, req llmwire.ChatRequest) (*llmwire.ChatResponse, error) {
	start := time.Now()
	resp, _, err := c.llm.Chat(ctx, req)
	if err != nil {
		return nil, err
	}
	run := store.Run{
		SongID:       songID,
		Role:         RoleChat,
		Model:        c.model,
		Prompt:       PromptChat,
		InputTokens:  int(llmwire.Tokens(resp.Usage.Input.Total)),
		OutputTokens: int(llmwire.Tokens(resp.Usage.Output.Total)),
		CostNanoUSD:  resp.Usage.Cost.NanoUSD,
		Millis:       time.Since(start).Milliseconds(),
	}
	// The call is paid for even when the answer was stopped meanwhile.
	if err := c.store.AddRun(context.WithoutCancel(ctx), run); err != nil {
		c.log.ErrorContext(ctx, "chat: recording the call", "song", songID, "err", err)
	}
	return resp, nil
}

// history is the conversation before the message being answered: the last texts said by either side, oldest
// first. Messages that arrived after it are left out, they get their own answer.
func history(th store.Thread, cur store.Item) []llmwire.Message {
	var msgs []llmwire.Message
	for _, it := range th.Items {
		var role llmwire.Role
		switch {
		case it.Kind == store.ItemUser && it.Seq < cur.Seq:
			role = llmwire.RoleUser
		case it.Kind == store.ItemAssistant:
			role = llmwire.RoleAssistant
		default:
			continue
		}
		text := it.Text
		if role == llmwire.RoleUser {
			if p := pointing(th, marksOf(it)); p != "" {
				text += "\n(" + p + ")"
			}
		}
		// Two messages in a row from one side (an answer that was stopped) read as one.
		if n := len(msgs); n > 0 && msgs[n-1].Role == role {
			msgs[n-1].Text += "\n\n" + text
			continue
		}
		msgs = append(msgs, llmwire.TextMessage(role, text))
	}
	if len(msgs) > historyTexts {
		msgs = msgs[len(msgs)-historyTexts:]
	}
	return msgs
}

// lastMessage is the message being answered as the model reads it: the words, what they point at, and the song as
// it stands.
func lastMessage(th store.Thread, ar around, j job) string {
	var b strings.Builder
	b.WriteString(j.msg.Text)
	if p := pointing(th, j.msg.Marks); p != "" {
		b.WriteString("\n\n" + p)
	}
	b.WriteString("\n\n" + stand(th, ar))
	return b.String()
}

// lineMarks are the marked lines of the message, by the lyrics version they belong to.
func lineMarks(marks []api.Mark) (ref string, lines []int) {
	for _, m := range marks {
		if m.Kind != api.MarkLine || m.Line < 1 {
			continue
		}
		if ref == "" {
			ref = m.Ref
		}
		if m.Ref == ref {
			lines = append(lines, m.Line)
		}
	}
	return ref, lines
}
