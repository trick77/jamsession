package chat

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/trick77/toolkit/llmwire"

	"github.com/trick77/jamsession/backend/internal/store"
	"github.com/trick77/jamsession/backend/internal/studio"
)

// The functions the model acts through.
const (
	toolWriteSong       = "write_song"
	toolChangeLyrics    = "change_lyrics"
	toolChangeStyle     = "change_style"
	toolSuggestNames    = "suggest_names"
	toolSetTitle        = "set_title"
	toolSetArtist       = "set_artist"
	toolRecord          = "record"
	toolExclude         = "exclude"
	toolRemoveExclusion = "remove_exclusion"
)

const (
	defaultVariants = 3
	maxVariants     = 8
	baseLatest      = "latest"
)

// object is the schema of a function's arguments. "required" is left out when nothing is: JSON Schema wants an
// array there, a nil slice marshals as null, and endpoints that check the schema refuse the whole request for it.
func object(required []string, props map[string]any) map[string]any {
	schema := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		schema["required"] = required
	}
	return schema
}

func str(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }

var baseParam = map[string]any{
	"type": "string", "enum": []string{"current", baseLatest},
	"description": `Which version to start from: "current" (default) is the one that counts; "latest" is the ` +
		`newest proposal, for refining a version just proposed and not taken over.`,
}

var tools = []llmwire.Tool{
	{
		Name: toolWriteSong,
		Description: "Write a whole new song from an idea: title ideas, the text and the style. For a song that " +
			"has nothing yet it also sets the title, makes text and style count, and starts the first recording.",
		Parameters: object([]string{"idea"}, map[string]any{
			"idea": str("What the song should be, with every detail the person gave: subject, mood, genre, language, voice."),
		}),
	},
	{
		Name: toolChangeLyrics,
		Description: "Rewrite the text as instructed, changing as little as possible. The result is a new version " +
			"on a card for the person to take over. Lines the person marked are passed along by themselves.",
		Parameters: object([]string{"instruction"}, map[string]any{
			"instruction": str("What should change, in the person's words."),
			"base":        baseParam,
		}),
	},
	{
		Name: toolChangeStyle,
		Description: "Change how the song sounds as instructed (tempo, mood, voice, instruments, genre); the rest " +
			"stays. The result is a new version on a card for the person to take over.",
		Parameters: object([]string{"instruction"}, map[string]any{
			"instruction": str("What should change, in the person's words."),
			"base":        baseParam,
		}),
	},
	{
		Name:        toolSuggestNames,
		Description: "Show three name ideas on a card; the person picks one by tapping.",
		Parameters: object([]string{"what"}, map[string]any{
			"what":        map[string]any{"type": "string", "enum": []string{studio.NameTitle, studio.NameArtist}},
			"instruction": str(`A wish for the names, if the person gave one ("kürzer", "auf Englisch").`),
		}),
	},
	{
		Name:        toolSetTitle,
		Description: "Give the song this title.",
		Parameters:  object([]string{"title"}, map[string]any{"title": str("The title.")}),
	},
	{
		Name:        toolSetArtist,
		Description: "Put the song under this artist name.",
		Parameters:  object([]string{"name"}, map[string]any{"name": str("The artist's name.")}),
	},
	{
		Name: toolRecord,
		Description: "Record the song from the text and style that count, in several variants. Its card shows " +
			"the progress. Only when the person asks to record or hear.",
		Parameters: object(nil, map[string]any{
			"count": map[string]any{"type": "integer", "minimum": 1, "maximum": maxVariants,
				"description": "How many variants; 3 unless the person asks otherwise."},
		}),
	},
	{
		Name:        toolExclude,
		Description: "Remember something the song must never have. Holds for every version written from now on.",
		Parameters: object([]string{"text"}, map[string]any{
			"text":       str(`The thing, in the person's words: "kein Autotune".`),
			"everywhere": map[string]any{"type": "boolean", "description": "True when it holds for all the person's songs."},
		}),
	},
	{
		Name:        toolRemoveExclusion,
		Description: "Forget something that was excluded.",
		Parameters: object([]string{"text"}, map[string]any{
			"text": str("The exclusion to drop, as listed under the song."),
		}),
	},
}

// refusal is a function's answer when it could not do what was asked for a reason the model can explain to the
// person or act on. Anything else that goes wrong fails the turn.
func refusal(format string, args ...any) string {
	return "NOT DONE: " + fmt.Sprintf(format, args...)
}

// run carries out one function call and returns what the model is told about it.
func (t *turn) run(call llmwire.ToolCall) (string, error) {
	args := call.Arguments
	if strings.TrimSpace(args) == "" {
		args = "{}"
	}
	parse := func(dst any) bool { return json.Unmarshal([]byte(args), dst) == nil }
	bad := refusal("the arguments of %s were not valid JSON for it", call.Name)

	switch call.Name {
	case toolWriteSong:
		var a writeSongArgs
		if !parse(&a) {
			return bad, nil
		}
		return t.writeSong(a)
	case toolChangeLyrics:
		var a changeArgs
		if !parse(&a) {
			return bad, nil
		}
		return t.changeLyrics(a)
	case toolChangeStyle:
		var a changeArgs
		if !parse(&a) {
			return bad, nil
		}
		return t.changeStyle(a)
	case toolSuggestNames:
		var a struct {
			What        string `json:"what"`
			Instruction string `json:"instruction"`
		}
		if !parse(&a) {
			return bad, nil
		}
		return t.suggestNames(a.What, a.Instruction)
	case toolSetTitle:
		var a struct {
			Title string `json:"title"`
		}
		if !parse(&a) || strings.TrimSpace(a.Title) == "" {
			return refusal("no title given"), nil
		}
		if err := t.c.store.SetTitle(t.ctx, t.songID, a.Title); err != nil {
			return "", err
		}
		t.changed()
		return fmt.Sprintf("The title is now %q.", strings.TrimSpace(a.Title)), nil
	case toolSetArtist:
		var a struct {
			Name string `json:"name"`
		}
		if !parse(&a) || strings.TrimSpace(a.Name) == "" {
			return refusal("no name given"), nil
		}
		if err := t.c.store.SetArtist(t.ctx, t.songID, a.Name); err != nil {
			return "", err
		}
		t.changed()
		return fmt.Sprintf("The song now goes under %q.", strings.TrimSpace(a.Name)), nil
	case toolRecord:
		var a struct {
			Count int `json:"count"`
		}
		if !parse(&a) {
			return bad, nil
		}
		return t.record(a.Count)
	case toolExclude:
		var a struct {
			Text       string `json:"text"`
			Everywhere bool   `json:"everywhere"`
		}
		if !parse(&a) || strings.TrimSpace(a.Text) == "" {
			return refusal("nothing to exclude given"), nil
		}
		return t.exclude(strings.TrimSpace(a.Text), a.Everywhere)
	case toolRemoveExclusion:
		var a struct {
			Text string `json:"text"`
		}
		if !parse(&a) || strings.TrimSpace(a.Text) == "" {
			return refusal("no exclusion named"), nil
		}
		return t.removeExclusion(strings.TrimSpace(a.Text))
	}
	return refusal("there is no function %q", call.Name), nil
}

type writeSongArgs struct {
	Idea string `json:"idea"`
}

type changeArgs struct {
	Instruction string `json:"instruction"`
	Base        string `json:"base"`
}

func exclusionTexts(th store.Thread) []string {
	out := make([]string, 0, len(th.Exclusions))
	for _, e := range th.Exclusions {
		out = append(out, e.Text)
	}
	return out
}

// card adds a card that shows the row ref.
func (t *turn) card(kind, ref string) error {
	return t.add(store.Item{Kind: kind, Ref: ref})
}

// namesCard adds a card with name ideas.
func (t *turn) namesCard(what string, names []string) error {
	data, err := json.Marshal(map[string]any{"what": what, "names": names})
	if err != nil {
		return err
	}
	return t.add(store.Item{Kind: store.ItemNames, Data: string(data)})
}

// suggested lists the names of that kind the thread's cards already showed.
func suggested(th store.Thread, what string) []string {
	var out []string
	for _, it := range th.Items {
		if it.Kind != store.ItemNames {
			continue
		}
		var d struct {
			What  string   `json:"what"`
			Names []string `json:"names"`
		}
		if json.Unmarshal([]byte(it.Data), &d) == nil && d.What == what {
			out = append(out, d.Names...)
		}
	}
	return out
}

// takenTitles are the titles a new one must differ from: every song's, and those already suggested here.
func (t *turn) takenTitles(th store.Thread) ([]string, error) {
	songs, err := t.c.store.Songs(t.ctx)
	if err != nil {
		return nil, err
	}
	taken := suggested(th, studio.NameTitle)
	for _, s := range songs {
		if s.Title != "" {
			taken = append(taken, s.Title)
		}
	}
	return taken, nil
}

// writeSong drafts a song and shows it as three cards. What the song did not have yet, it now has: the title, the
// text and style that count, and a first recording.
func (t *turn) writeSong(a writeSongArgs) (string, error) {
	if t.wrote {
		return refusal("a song was already written in this turn"), nil
	}
	th, err := t.c.store.Thread(t.ctx, t.songID)
	if err != nil {
		return "", err
	}
	taken, err := t.takenTitles(th)
	if err != nil {
		return "", err
	}
	d, err := t.c.studio.Draft(t.ctx, studio.DraftRequest{
		SongID: t.songID, Idea: a.Idea, Said: t.job.msg.Text, Taken: taken, Exclusions: exclusionTexts(th),
	})
	if err != nil {
		return "", err
	}
	t.wrote = true

	if len(d.Titles) > 0 {
		if err := t.namesCard(studio.NameTitle, d.Titles); err != nil {
			return "", err
		}
	}
	lyrics, err := t.c.store.AddLyrics(t.ctx, t.songID, d.Lyrics, d.Language)
	if err != nil {
		return "", err
	}
	if err := t.card(store.ItemLyrics, lyrics.ID); err != nil {
		return "", err
	}
	d.Style.SongID = t.songID
	style, err := t.c.store.AddStyle(t.ctx, d.Style)
	if err != nil {
		return "", err
	}
	if err := t.card(store.ItemStyle, style.ID); err != nil {
		return "", err
	}

	var told []string
	if th.Song.Title == "" && len(d.Titles) > 0 {
		if err := t.c.store.SetTitle(t.ctx, t.songID, d.Titles[0]); err != nil {
			return "", err
		}
		told = append(told, fmt.Sprintf("The title is %q; two more ideas are on a card.", d.Titles[0]))
	}
	first := th.Song.LyricsID == "" && th.Song.StyleID == ""
	if th.Song.LyricsID == "" {
		if err := t.c.store.UseLyrics(t.ctx, t.songID, lyrics.ID); err != nil {
			return "", err
		}
	}
	if th.Song.StyleID == "" {
		if err := t.c.store.UseStyle(t.ctx, t.songID, style.ID); err != nil {
			return "", err
		}
	}
	t.changed()
	if !first {
		told = append(told, `The new text and style are on cards. They do NOT count yet: the person takes each over with "Übernehmen".`)
		return strings.Join(told, " "), nil
	}
	told = append(told, "Text and style are written and count.")
	if len(th.Recordings) == 0 {
		if _, err := t.c.rec.Record(t.ctx, t.songID, lyrics.ID, style.ID, defaultVariants); err != nil {
			return "", err
		}
		t.recorded = true
		told = append(told, "The first recording has started, in three variants; it takes a few minutes.")
	}
	return strings.Join(told, " "), nil
}

// changeLyrics rewrites the text into a new version on a card. It counts only if the song had no text that did.
func (t *turn) changeLyrics(a changeArgs) (string, error) {
	th, err := t.c.store.Thread(t.ctx, t.songID)
	if err != nil {
		return "", err
	}
	// Marked lines name the version they were tapped in; that is the one to rewrite.
	ref, lines := lineMarks(t.job.msg.Marks)
	base, ok := lyricsByID(th, ref)
	if !ok {
		if ref != "" {
			lines = nil // marks in a version that is gone point at nothing
		}
		if a.Base != baseLatest {
			base, ok = currentLyrics(th)
		}
		if !ok {
			base, ok = latestLyrics(th)
		}
	}
	if !ok {
		return refusal("the song has no text yet; write it with %s", toolWriteSong), nil
	}
	style, _ := currentStyle(th)
	out, err := t.c.studio.RewriteLyrics(t.ctx, studio.LyricsRequest{
		SongID: t.songID, Lyrics: base.Body, Language: base.Language, Instruction: a.Instruction,
		Lines: lines, Style: style, Exclusions: exclusionTexts(th),
	})
	if err != nil {
		return "", err
	}
	// The version names the one it was rewritten from: that need not be the one made just before it.
	lyrics, err := t.c.store.AddLyricsFrom(t.ctx, t.songID, base.ID, out.Body, out.Language)
	if err != nil {
		return "", err
	}
	if err := t.card(store.ItemLyrics, lyrics.ID); err != nil {
		return "", err
	}
	if th.Song.LyricsID != "" {
		return `The new text version is on a card. It does NOT count yet: the person takes it over with "Übernehmen". Nothing was recorded.`, nil
	}
	if err := t.c.store.UseLyrics(t.ctx, t.songID, lyrics.ID); err != nil {
		return "", err
	}
	t.changed()
	return "The new text version is on a card and counts.", nil
}

// changeStyle changes the sound into a new version on a card. It counts only if the song had no style that did.
func (t *turn) changeStyle(a changeArgs) (string, error) {
	th, err := t.c.store.Thread(t.ctx, t.songID)
	if err != nil {
		return "", err
	}
	var base store.Style
	ok := false
	if a.Base != baseLatest {
		base, ok = currentStyle(th)
	}
	if !ok {
		base, ok = latestStyle(th)
	}
	if !ok {
		return refusal("the song has no style yet; write it with %s", toolWriteSong), nil
	}
	lyrics, _ := currentLyrics(th)
	out, err := t.c.studio.ChangeStyle(t.ctx, studio.StyleRequest{
		SongID: t.songID, Style: base, Instruction: a.Instruction, Lyrics: lyrics.Body, Exclusions: exclusionTexts(th),
	})
	if err != nil {
		return "", err
	}
	out.SongID = t.songID
	style, err := t.c.store.AddStyle(t.ctx, out)
	if err != nil {
		return "", err
	}
	if err := t.card(store.ItemStyle, style.ID); err != nil {
		return "", err
	}
	if th.Song.StyleID != "" {
		return fmt.Sprintf(`The new style version is on a card (%s). It does NOT count yet: the person takes it over with "Übernehmen". Nothing was recorded.`, style.Summary), nil
	}
	if err := t.c.store.UseStyle(t.ctx, t.songID, style.ID); err != nil {
		return "", err
	}
	t.changed()
	return fmt.Sprintf("The new style version is on a card and counts (%s).", style.Summary), nil
}

// suggestNames shows name ideas on a card.
func (t *turn) suggestNames(what, instruction string) (string, error) {
	if what != studio.NameTitle && what != studio.NameArtist {
		return refusal(`what must be %q or %q`, studio.NameTitle, studio.NameArtist), nil
	}
	th, err := t.c.store.Thread(t.ctx, t.songID)
	if err != nil {
		return "", err
	}
	lyrics, ok := currentLyrics(th)
	if !ok {
		if lyrics, ok = latestLyrics(th); !ok {
			return refusal("the song has no text yet to name it from; write it with %s", toolWriteSong), nil
		}
	}
	style, ok := currentStyle(th)
	if !ok {
		style, _ = latestStyle(th)
	}
	var taken []string
	if what == studio.NameTitle {
		if taken, err = t.takenTitles(th); err != nil {
			return "", err
		}
	} else {
		artists, err := t.c.store.Artists(t.ctx)
		if err != nil {
			return "", err
		}
		taken = suggested(th, studio.NameArtist)
		for _, a := range artists {
			taken = append(taken, a.Name)
		}
	}
	names, err := t.c.studio.SuggestNames(t.ctx, studio.NamesRequest{
		SongID: t.songID, What: what, Lyrics: lyrics.Body, Language: lyrics.Language, Style: style,
		Instruction: instruction, Taken: taken,
	})
	if err != nil {
		return "", err
	}
	if err := t.namesCard(what, names); err != nil {
		return "", err
	}
	return fmt.Sprintf("Name ideas are on a card for the person to pick from: %s. Nothing was renamed.",
		strings.Join(names, ", ")), nil
}

// record queues a recording of the text and style that count.
func (t *turn) record(count int) (string, error) {
	if t.recorded {
		return "A recording was already started in this turn; no second one was queued.", nil
	}
	th, err := t.c.store.Thread(t.ctx, t.songID)
	if err != nil {
		return "", err
	}
	lyrics, okLyrics := currentLyrics(th)
	style, okStyle := currentStyle(th)
	if !okLyrics || !okStyle {
		return refusal("the song has no text and style that count yet"), nil
	}
	if count == 0 {
		count = defaultVariants
	}
	count = min(max(count, 1), maxVariants)

	// The music model takes text and style only up to a length together. A style that no longer fits beside the
	// text is shortened into a version of its own; the words are never cut.
	caption, err := studio.Fit(style.Caption, lyrics.Body)
	if errors.Is(err, studio.ErrLyricsTooLong) {
		return refusal("the text is too long to be recorded in one piece. Tell the person and offer to shorten it."), nil
	}
	if err != nil {
		return "", err
	}
	if caption != style.Caption {
		shorter := style
		shorter.Caption = caption
		if style, err = t.c.store.AddStyle(t.ctx, shorter); err != nil {
			return "", err
		}
		if err := t.card(store.ItemStyle, style.ID); err != nil {
			return "", err
		}
		if err := t.c.store.UseStyle(t.ctx, t.songID, style.ID); err != nil {
			return "", err
		}
		t.changed()
	}
	if _, err := t.c.rec.Record(t.ctx, t.songID, lyrics.ID, style.ID, count); err != nil {
		return "", err
	}
	t.recorded = true
	t.changed()
	note := ""
	if last, ok := latestLyrics(th); ok && last.ID != lyrics.ID {
		note += " A newer text version is not taken over and was NOT used."
	}
	if last, ok := latestStyle(th); ok && last.ID != th.Song.StyleID {
		note += " A newer style version is not taken over and was NOT used."
	}
	return fmt.Sprintf("Recording started: %d variant(s) of the text and style that count; it takes a few minutes.%s",
		count, note), nil
}

// sameText compares what people typed: without case and surrounding space.
func sameText(a, b string) bool {
	return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b))
}

// exclude remembers something the song, or every song, must never have.
func (t *turn) exclude(text string, everywhere bool) (string, error) {
	th, err := t.c.store.Thread(t.ctx, t.songID)
	if err != nil {
		return "", err
	}
	for _, e := range th.Exclusions {
		if sameText(e.Text, text) {
			return fmt.Sprintf("%q was excluded already.", e.Text), nil
		}
	}
	songID := t.songID
	if everywhere {
		songID = ""
	}
	if _, err := t.c.store.AddExclusion(t.ctx, songID, text); err != nil {
		return "", err
	}
	t.changed()
	return fmt.Sprintf("Remembered: %q holds for every version written from now on. The text and style as they "+
		"stand were NOT changed, nor any version written earlier in this answer; change them if they have it. "+
		"The text's section headings name instruments too.", text), nil
}

// removeExclusion forgets an exclusion, found by its text or a part of it.
func (t *turn) removeExclusion(text string) (string, error) {
	th, err := t.c.store.Thread(t.ctx, t.songID)
	if err != nil {
		return "", err
	}
	var found *store.Exclusion
	for i, e := range th.Exclusions {
		if sameText(e.Text, text) {
			found = &th.Exclusions[i]
			break
		}
	}
	if found == nil {
		needle := strings.ToLower(text)
		for i, e := range th.Exclusions {
			have := strings.ToLower(e.Text)
			if have != "" && (strings.Contains(have, needle) || strings.Contains(needle, have)) {
				found = &th.Exclusions[i]
				break
			}
		}
	}
	if found == nil {
		return refusal("no such exclusion. Excluded are: %s", orNone(strings.Join(exclusionTexts(th), "; "))), nil
	}
	if err := t.c.store.RemoveExclusion(t.ctx, found.ID); err != nil {
		return "", err
	}
	t.changed()
	return fmt.Sprintf("%q is no longer excluded.", found.Text), nil
}
