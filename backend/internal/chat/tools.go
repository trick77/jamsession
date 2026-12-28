package chat

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/trick77/toolkit/llmwire"

	"github.com/trick77/jamsession/backend/internal/store"
	"github.com/trick77/jamsession/backend/internal/studio"
	"github.com/trick77/jamsession/backend/internal/workerapi"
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
	toolRecordFrom      = "record_from"
	toolExclude         = "exclude"
	toolRemoveExclusion = "remove_exclusion"
	toolLookUpStyle     = "look_up_style"
	toolLookUpLyrics    = "look_up_lyrics"
	toolMakeCover       = "make_cover"
	toolChangeCover     = "change_cover"
	toolSetAlbum        = "set_album"
	toolMoveMelody      = "move_melody"
	toolFollowTune      = "follow_tune"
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

func boolean(desc string) map[string]any {
	return map[string]any{"type": "boolean", "description": desc}
}

const sheetParam = `A style sheet to write the sound from: the sheet id look_up_style answered, or the name of ` +
	`a style sheet that is kept.`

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
			"idea":  str("What the song should be, with every detail the person gave: subject, mood, genre, language, voice."),
			"sheet": str(sheetParam),
			"like": str(`Only when the person's message itself names a song, artist or genre as the model for the ` +
				`sound ("klingt wie Kraftwerk"): what they named, and nothing else. Never what the song is about, ` +
				`never the artist the song goes under. Not together with sheet.`),
			"like_is_song": boolean("True when the person names one particular song as the model."),
			"no_recording": boolean(`True only when the person said not to record yet ("do not record yet").`),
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
			"stays. With a sheet the style is written from it. The result is a new version on a card for the " +
			"person to take over.",
		Parameters: object([]string{"instruction"}, map[string]any{
			"instruction": str("What should change, in the person's words, without the name of any real artist or song."),
			"base":        baseParam,
			"sheet":       str(sheetParam),
		}),
	},
	{
		Name: toolLookUpStyle,
		Description: "Put how a song, artist or genre sounds on a card as a style sheet: the one kept for it, " +
			"else one written now and kept. Only for what the person named as the model for the sound. " +
			"It changes nothing about the song: pass the sheet on to change_style or write_song.",
		Parameters: object([]string{"query"}, map[string]any{
			"query": str(`What the person named, and nothing else: the song with who it is by, the artist, or the genre.`),
			"song":  boolean("True when the query names one particular song."),
		}),
	},
	{
		Name: toolLookUpLyrics,
		Description: "Get the words of a song that exists and put them on a card as a version of this song's " +
			"text: those kept for it, else looked up on the web and kept. For working with them: translating, " +
			"rewriting, singing them anew.",
		Parameters: object([]string{"query"}, map[string]any{
			"query": str(`The song with who it is by, and nothing else ("Autobahn by Kraftwerk").`),
		}),
	},
	{
		Name: toolMakeCover,
		Description: "Paint a cover from the song's text. Its card shows the progress. A song has none until it " +
			"is finished, or the person asks for one.",
		Parameters: object(nil, map[string]any{
			"instruction": str(`The person's wish for the picture, if they gave one ("gemalt, viel Blau").`),
			"with_title":  boolean("Whether the title is lettered into the picture; true unless the person wants no writing."),
		}),
	},
	{
		Name:        toolChangeCover,
		Description: "Change the cover there is, keeping the rest of the picture. Its card shows the progress.",
		Parameters: object([]string{"instruction"}, map[string]any{
			"instruction": str("What should change about the picture, in the person's words."),
			"cover": map[string]any{"type": "integer", "description": "Only when the person means another picture " +
				`than the one that counts ("the first cover", "the one without the moon"): its number in the list of covers.`},
		}),
	},
	{
		Name:        toolSetAlbum,
		Description: `Put the song on the album of this title, creating it; "" takes the song off its album.`,
		Parameters:  object([]string{"title"}, map[string]any{"title": str("The album's title.")}),
	},
	{
		Name:        toolSuggestNames,
		Description: "Show three name ideas on a card; the person picks one by tapping.",
		Parameters: object([]string{"what"}, map[string]any{
			"what":        map[string]any{"type": "string", "enum": []string{studio.NameTitle, studio.NameArtist, studio.NameAlbum}},
			"instruction": str(`A wish for the names, if the person gave one ("shorter", "in English").`),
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
		Name: toolRecordFrom,
		Description: `"Ab hier neu": keep a finished take up to a point and record the rest of it again, as one ` +
			"new take with the same text and style as that take. Its card shows the progress. The new take " +
			"replaces nothing until the person takes it over. Not for a changed text or style: that is record.",
		Parameters: object([]string{"take", "seconds"}, map[string]any{
			"recording": map[string]any{"type": "integer", "minimum": 1,
				"description": "The number of the recording the take belongs to, as given with the marked moment " +
					`or under the song ("recording 2, take 1" is 2). Take numbers come again on every recording: ` +
					"pass it whenever it is clear which recording is meant. Without it the take is the marked " +
					"one, else the one of that number in the newest recording that has one."},
			"take": map[string]any{"type": "integer", "minimum": 1,
				"description": `The take's number as the person sees it on its card ("Recording 2" is 2), as given ` +
					"with the marked moment or under the song."},
			"seconds": map[string]any{"type": "number",
				"description": "The point in the take, in seconds from its start, from which it is recorded again; " +
					"everything before it is kept."},
		}),
	},
	{
		Name: toolMoveMelody,
		Description: "Have the melody of the song's tune sung higher or lower, by whole octaves. Counts at once, for " +
			"recordings started from then on.",
		Parameters: object([]string{"octaves"}, map[string]any{
			"octaves": map[string]any{"type": "integer", "minimum": -workerapi.MaxOctaves, "maximum": workerapi.MaxOctaves,
				"description": "Where the voice then lies against the dropped recording, not the step from where it is: " +
					`0 as high as in it, 1 an octave higher, -1 an octave lower. "Another octave higher" from 1 is 2.`},
		}),
	},
	{
		Name: toolFollowTune,
		Description: "Whether recordings started from now on follow the song's tune. false takes the tune off the " +
			"song, true puts the last one back.",
		Parameters: object([]string{"follow"}, map[string]any{"follow": boolean("False to record without the tune.")}),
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
		return t.setTitle(strings.TrimSpace(a.Title))
	case toolSetAlbum:
		var a struct {
			Title *string `json:"title"`
		}
		if !parse(&a) || a.Title == nil {
			return refusal(`no album title given; "" takes the song off its album`), nil
		}
		return t.setAlbum(strings.TrimSpace(*a.Title))
	case toolLookUpStyle:
		var a struct {
			Query string `json:"query"`
			Song  bool   `json:"song"`
		}
		if !parse(&a) || strings.TrimSpace(a.Query) == "" {
			return refusal("nothing to look up given"), nil
		}
		return t.lookUpStyle(strings.TrimSpace(a.Query), a.Song)
	case toolLookUpLyrics:
		var a struct {
			Query string `json:"query"`
		}
		if !parse(&a) || strings.TrimSpace(a.Query) == "" {
			return refusal("no song named"), nil
		}
		return t.lookUpLyrics(strings.TrimSpace(a.Query))
	case toolMakeCover:
		var a struct {
			Instruction string `json:"instruction"`
			WithTitle   *bool  `json:"with_title"`
		}
		if !parse(&a) {
			return bad, nil
		}
		return t.makeCover(a.Instruction, a.WithTitle == nil || *a.WithTitle)
	case toolChangeCover:
		var a struct {
			Instruction string `json:"instruction"`
			Cover       int    `json:"cover"`
		}
		if !parse(&a) || strings.TrimSpace(a.Instruction) == "" {
			return refusal("no change to the cover given"), nil
		}
		return t.changeCover(strings.TrimSpace(a.Instruction), a.Cover)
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
		// An artist there already may be spelled another way than was passed.
		th, err := t.c.store.Thread(t.ctx, t.songID)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("The song now goes under %q.", th.Song.Artist), nil
	case toolRecord:
		var a struct {
			Count int `json:"count"`
		}
		if !parse(&a) {
			return bad, nil
		}
		return t.record(a.Count)
	case toolRecordFrom:
		var a recordFromArgs
		if !parse(&a) {
			return bad, nil
		}
		return t.recordFrom(a)
	case toolMoveMelody:
		var a struct {
			Octaves *int `json:"octaves"`
		}
		if !parse(&a) || a.Octaves == nil {
			return refusal("no octaves given; 0 puts the voice back where the tune has it"), nil
		}
		return t.moveMelody(*a.Octaves)
	case toolFollowTune:
		var a struct {
			Follow *bool `json:"follow"`
		}
		if !parse(&a) || a.Follow == nil {
			return refusal("follow is true or false"), nil
		}
		return t.followTune(*a.Follow)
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
	Idea       string `json:"idea"`
	Sheet      string `json:"sheet"`
	Like       string `json:"like"`
	LikeIsSong bool   `json:"like_is_song"`
	// The first draft starts a recording by itself, unless the person said not to.
	NoRecording bool `json:"no_recording"`
}

type changeArgs struct {
	Instruction string `json:"instruction"`
	Base        string `json:"base"`
	Sheet       string `json:"sheet"`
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
	artist, err := t.artist(th)
	if err != nil {
		return "", err
	}
	var told []string
	sheet, note, err := t.sheetFor(th, a)
	if err != nil {
		return "", err
	}
	if note != "" {
		told = append(told, note)
	}
	d, err := t.c.studio.Draft(t.ctx, studio.DraftRequest{
		SongID: t.songID, Idea: a.Idea, Said: t.job.msg.Text, Taken: taken, Exclusions: exclusionTexts(th),
		Sheet: sheet, Tune: t.tuneFor(th),
		ArtistSound: artist.Sound, ArtistVoice: artist.Voice, ArtistProven: artist.Proven,
	})
	if err != nil {
		return "", err
	}
	t.wrote = true
	if sheet != nil {
		d.Style.SheetID = sheet.ID
	}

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

	title := th.Song.Title
	if title == "" && len(d.Titles) > 0 {
		title = d.Titles[0]
		if err := t.c.store.SetTitle(t.ctx, t.songID, title); err != nil {
			return "", err
		}
		told = append(told, fmt.Sprintf("The title is %q; two more ideas are on a card.", title))
	}
	tookText, tookStyle := th.Song.LyricsID == "", th.Song.StyleID == ""
	first := tookText && tookStyle
	if tookText {
		if err := t.c.store.UseLyrics(t.ctx, t.songID, lyrics.ID); err != nil {
			return "", err
		}
	}
	if tookStyle {
		if err := t.c.store.UseStyle(t.ctx, t.songID, style.ID); err != nil {
			return "", err
		}
	}
	t.changed()
	// A song may have a text and no style (its words are from a song that exists), or the other way round: what
	// was missing counts at once, the rest waits to be taken over. The model is told which is which.
	const waits = `It does NOT count yet: the person takes it over with "Use this".`
	switch {
	case first:
	case tookStyle:
		told = append(told, "The new style is on a card and counts: the song had none. The new text is on a card too. "+waits+
			" Nothing was recorded: the text that counts is the one from before.")
		return strings.Join(told, " "), nil
	case tookText:
		told = append(told, "The new text is on a card and counts: the song had none. The new style is on a card too. "+waits+
			" Nothing was recorded.")
		return strings.Join(told, " "), nil
	default:
		told = append(told, `The new text and style are on cards. They do NOT count yet: the person takes each over with "Use this".`)
		return strings.Join(told, " "), nil
	}
	told = append(told, "Text and style are written and count.")
	if a.NoRecording {
		told = append(told, "No recording was started, as asked; the person says when to record.")
	} else if len(th.Recordings) == 0 {
		if th, err = t.awaitTune(); err != nil {
			return "", err
		}
		if _, err := t.c.rec.Record(t.ctx, t.songID, lyrics.ID, style.ID, defaultVariants); err != nil {
			return "", err
		}
		t.recorded = true
		told = append(told, "The first recording has started, in three variants; it takes a few minutes."+startsWith(th))
	}
	return strings.Join(told, " "), nil
}

// sheetFor finds the style sheet a new song is written from: the one named, or one looked up for what the song
// should sound like. nil for none. A sheet that is asked for and cannot be had does not stop the song: it is
// written without, and note says so.
func (t *turn) sheetFor(th store.Thread, a writeSongArgs) (*store.Sheet, string, error) {
	ref, like := strings.TrimSpace(a.Sheet), strings.TrimSpace(a.Like)
	if ref != "" {
		sheet, ok, err := t.resolveSheet(th, ref)
		if err != nil {
			return nil, "", err
		}
		if ok {
			return &sheet, fmt.Sprintf("The sound is written from the style sheet %q.", sheet.Name), nil
		}
		if like == "" {
			like = ref // a name that is no sheet yet is one to look up
		}
	}
	if like == "" {
		return nil, "", nil
	}
	sheet, web, err := t.lookUp(like, a.LikeIsSong)
	if err != nil {
		if t.ctx.Err() != nil {
			return nil, "", err
		}
		t.c.log.WarnContext(t.ctx, "chat: style not looked up", "song", t.songID, "err", err)
		return nil, fmt.Sprintf("How %q sounds could NOT be looked up; the song is written without it.", like), nil
	}
	return &sheet, fmt.Sprintf("How %q sounds is on a card (%s) and the sound is written from it.%s", sheet.Name, sheet.Summary, web), nil
}

// lookUp finds the reference for what the query names and puts it on a card. note is a remark for the model about
// where it came from, when that is worth a word to the person.
func (t *turn) lookUp(query string, song bool) (sheet store.Sheet, note string, err error) {
	sheet, fresh, err := t.c.reference(t.ctx, t.songID, query, song)
	if err != nil {
		return store.Sheet{}, "", err
	}
	if err := t.card(store.ItemSheet, sheet.ID); err != nil {
		return store.Sheet{}, "", err
	}
	switch {
	case song && sheet.Kind == store.SheetArtist:
		note = " The song itself is not known, so this is how the artist sounds; say so in a few words."
	case fresh && !sheet.Known:
		note = ` This is a guess: the thing is not well known here. Say so in a few words; with "Search the web" on ` +
			`the card the person can have it read up.`
	}
	return sheet, note, nil
}

// lookUpStyle is lookUp as the model calls it: the answer hands the sheet on to the function that uses it.
func (t *turn) lookUpStyle(query string, song bool) (string, error) {
	th, err := t.c.store.Thread(t.ctx, t.songID)
	if err != nil {
		return "", err
	}
	sheet, web, err := t.lookUp(query, song)
	if err != nil {
		return "", err
	}
	next := fmt.Sprintf("call %s with sheet %q", toolChangeStyle, sheet.ID)
	// A song that has its words from one that exists has a text and no style: that is not a song to write.
	if len(th.Styles) == 0 && len(th.Lyrics) == 0 {
		next = fmt.Sprintf("call %s with sheet %q", toolWriteSong, sheet.ID)
	}
	return fmt.Sprintf("How %q sounds is on a card: %s (sheet id %s).%s Nothing about the song has changed yet: now %s.",
		sheet.Name, sheet.Summary, sheet.ID, web, next), nil
}

// resolveSheet finds the reference the model means: one of this thread by its id, else any that is kept under
// that name. Only the whole name counts: "Queen" must not find "Queens of the Stone Age", it is looked up
// instead. One that holds a song's words and nothing about its sound is none to write a sound from.
func (t *turn) resolveSheet(th store.Thread, ref string) (store.Sheet, bool, error) {
	if i := slices.IndexFunc(th.Sheets, func(sh store.Sheet) bool { return sh.ID == ref }); i >= 0 && th.Sheets[i].Traits != "" {
		return th.Sheets[i], true, nil
	}
	sheet, ok, err := t.c.findSheet(t.ctx, store.SheetKey(ref))
	if err != nil || !ok || sheet.Traits == "" {
		return store.Sheet{}, false, err
	}
	return sheet, true, t.c.store.UseSheet(t.ctx, sheet.ID)
}

// knownSheets names the style sheets the model can pass, for a refusal it can act on.
func (t *turn) knownSheets(th store.Thread) string {
	var names []string
	for _, sh := range th.Sheets {
		names = append(names, fmt.Sprintf("%q (sheet id %s)", sh.Name, sh.ID))
	}
	if kept, err := t.kept(); err == nil {
		for _, sh := range kept {
			if !slices.ContainsFunc(th.Sheets, func(have store.Sheet) bool { return have.ID == sh.ID }) {
				names = append(names, fmt.Sprintf("%q (kept)", sh.Name))
			}
		}
	}
	if len(names) == 0 {
		return "none"
	}
	return strings.Join(names, "; ")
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
	artist, err := t.artist(th)
	if err != nil {
		return "", err
	}
	out, err := t.c.studio.RewriteLyrics(t.ctx, studio.LyricsRequest{
		SongID: t.songID, Lyrics: base.Body, Language: base.Language, Instruction: a.Instruction,
		Lines: lines, Style: style, Exclusions: exclusionTexts(th), Tune: t.tuneFor(th), ArtistVoice: artist.Voice,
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
		return `The new text version is on a card. It does NOT count yet: the person takes it over with "Use this". Nothing was recorded.`, nil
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
	// A song that got its words from one that exists has a text and no style yet: its first style is written
	// from nothing but the words and the instruction.
	if _, hasText := latestLyrics(th); !ok && !hasText {
		return refusal("the song has no style yet; write it with %s", toolWriteSong), nil
	}
	var sheet *store.Sheet
	from := ""
	if ref := strings.TrimSpace(a.Sheet); ref != "" {
		found, ok, err := t.resolveSheet(th, ref)
		if err != nil {
			return "", err
		}
		if !ok {
			return refusal("there is no style sheet %q. There are: %s. A song, artist or genre that is not among them is looked up with %s first",
				ref, t.knownSheets(th), toolLookUpStyle), nil
		}
		sheet, from = &found, fmt.Sprintf(" It is written from the style sheet %q.", found.Name)
	}
	lyrics, _ := currentLyrics(th)
	artist, err := t.artist(th)
	if err != nil {
		return "", err
	}
	out, err := t.c.studio.ChangeStyle(t.ctx, studio.StyleRequest{
		SongID: t.songID, Style: base, Instruction: a.Instruction, Lyrics: lyrics.Body, Exclusions: exclusionTexts(th),
		Sheet: sheet, Tune: t.tuneFor(th), ArtistSound: artist.Sound,
	})
	if err != nil {
		return "", err
	}
	out.SongID = t.songID
	if sheet != nil {
		out.SheetID = sheet.ID
	}
	style, err := t.c.store.AddStyle(t.ctx, out)
	if err != nil {
		return "", err
	}
	if err := t.card(store.ItemStyle, style.ID); err != nil {
		return "", err
	}
	if th.Song.StyleID != "" {
		return fmt.Sprintf(`The new style version is on a card (%s).%s It does NOT count yet: the person takes it over with "Use this". Nothing was recorded.`, style.Summary, from), nil
	}
	if err := t.c.store.UseStyle(t.ctx, t.songID, style.ID); err != nil {
		return "", err
	}
	t.changed()
	return fmt.Sprintf("The new style version is on a card and counts (%s).%s", style.Summary, from), nil
}

// suggestNames shows name ideas on a card.
func (t *turn) suggestNames(what, instruction string) (string, error) {
	if what != studio.NameTitle && what != studio.NameArtist && what != studio.NameAlbum {
		return refusal(`what must be %q, %q or %q`, studio.NameTitle, studio.NameArtist, studio.NameAlbum), nil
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
	switch what {
	case studio.NameTitle:
		if taken, err = t.takenTitles(th); err != nil {
			return "", err
		}
	case studio.NameArtist:
		// No artist is suggested that there already is: picking it would put the song under someone else.
		artists, err := t.c.store.Artists(t.ctx)
		if err != nil {
			return "", err
		}
		taken = suggested(th, studio.NameArtist)
		for _, a := range artists {
			taken = append(taken, a.Name)
		}
	case studio.NameAlbum:
		// An album the artist has is picked by naming it, not suggested as new; and an album is not called after
		// the one song.
		albums, err := t.c.store.Albums(t.ctx, th.Song.ArtistID)
		if err != nil {
			return "", err
		}
		taken = suggested(th, studio.NameAlbum)
		for _, al := range albums {
			taken = append(taken, al.Title)
		}
		if th.Song.Title != "" {
			taken = append(taken, th.Song.Title)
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

// setTitle names the song. A cover that spells the old title does not follow by itself: the model is told to
// offer it.
func (t *turn) setTitle(title string) (string, error) {
	if err := t.c.store.SetTitle(t.ctx, t.songID, title); err != nil {
		return "", err
	}
	t.changed()
	told := fmt.Sprintf("The title is now %q.", title)
	if t.c.paint == nil {
		return told, nil
	}
	th, err := t.c.store.Thread(t.ctx, t.songID)
	if err != nil {
		return "", err
	}
	cover, ok := coverByID(th, th.Song.CoverID)
	if !ok {
		cover, ok = latestCover(th)
	}
	if ok && cover.Lettering != "" && !spells(cover.Lettering, title) {
		told += fmt.Sprintf(` The cover still spells %q. Do not change it unasked: offer the suggestion `+
			`">> Titel auf dem Cover anpassen"; when the person says so, call %s with it.`, cover.Lettering, toolChangeCover)
	}
	return told, nil
}

// setAlbum puts the song on an album of its artist, or takes it off with "".
func (t *turn) setAlbum(title string) (string, error) {
	if err := t.c.store.SetAlbum(t.ctx, t.songID, title); err != nil {
		return "", err
	}
	t.changed()
	if title == "" {
		return "The song is no longer on an album.", nil
	}
	// An album there already may be spelled another way than was passed.
	th, err := t.c.store.Thread(t.ctx, t.songID)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("The song is now on the album %q.", th.Song.Album), nil
}

// noCovers is the answer of the cover functions where there is no image service. It is no failure: the
// conversation goes on without pictures.
func noCovers() string {
	return refusal("covers cannot be made here, no image service is set up. Tell the person so in plain words; " +
		"everything else works as usual")
}

// makeCover has a new picture painted from the song as it stands.
func (t *turn) makeCover(instruction string, withTitle bool) (string, error) {
	if t.c.paint == nil {
		return noCovers(), nil
	}
	if t.painted {
		return "A cover was already started in this turn; no second one was queued.", nil
	}
	th, err := t.c.store.Thread(t.ctx, t.songID)
	if err != nil {
		return "", err
	}
	lyrics, ok := currentLyrics(th)
	if !ok {
		if lyrics, ok = latestLyrics(th); !ok {
			return refusal("the song has no text yet to picture; write it with %s", toolWriteSong), nil
		}
	}
	style, ok := currentStyle(th)
	if !ok {
		style, _ = latestStyle(th)
	}
	artist, err := t.artist(th)
	if err != nil {
		return "", err
	}
	req, err := t.c.studio.CoverBrief(t.ctx, studio.CoverBriefRequest{
		SongID: t.songID, Title: th.Song.Title, Artist: th.Song.Artist, Lyrics: lyrics.Body, StyleSummary: style.Summary,
		ArtistLook: artist.Look, Instruction: instruction, Lettering: withTitle, Exclusions: exclusionTexts(th),
	})
	if err != nil {
		return "", err
	}
	req.BaseID = "" // a new picture, whatever came back
	if _, err := t.c.paint.Paint(t.ctx, t.songID, req); err != nil {
		return "", err
	}
	t.painted = true
	t.changed()
	counts := "It becomes the song's cover when it is done."
	if th.Song.CoverID != "" {
		counts = `It does NOT count yet: the person takes it over with "Use this" once it is done.`
	}
	return fmt.Sprintf("A new cover is being made (%s %s); its card shows the progress, it takes about a minute. %s",
		req.Summary, writing(req.Lettering), counts), nil
}

// writing says for the model what a cover spells.
func writing(lettering string) string {
	if lettering == "" {
		return "No writing on it."
	}
	return fmt.Sprintf("It spells %q.", lettering)
}

// paintedCovers are the covers there is a picture of, oldest first: the order in which the model counts them.
func paintedCovers(th store.Thread) []store.Cover {
	var out []store.Cover
	for _, c := range th.Covers {
		if c.Status == store.CoverDone && c.HasImage {
			out = append(out, c)
		}
	}
	return out
}

// changeCover has a cover painted again with a change: the numbered one, else the one that counts, or else the
// newest finished one.
func (t *turn) changeCover(instruction string, number int) (string, error) {
	if t.c.paint == nil {
		return noCovers(), nil
	}
	if t.painted {
		return "A cover was already started in this turn; no second one was queued.", nil
	}
	th, err := t.c.store.Thread(t.ctx, t.songID)
	if err != nil {
		return "", err
	}
	finished := func(c store.Cover) bool { return c.Status == store.CoverDone && c.HasImage }
	base, ok := coverByID(th, th.Song.CoverID)
	if number != 0 {
		there := paintedCovers(th)
		if number < 1 || number > len(there) {
			return refusal("there is no cover %d; the song has %d", number, len(there)), nil
		}
		base, ok = there[number-1], true
	}
	if !ok || !finished(base) {
		ok = false
		for i := len(th.Covers) - 1; i >= 0 && !ok; i-- {
			if finished(th.Covers[i]) {
				base, ok = th.Covers[i], true
			}
		}
	}
	if !ok {
		if slices.ContainsFunc(th.Covers, pending) {
			return refusal("the cover is still being made and can only be changed once it is there. Tell the " +
				"person to ask again in a moment"), nil
		}
		return refusal("the song has no cover yet to change; offer to make one (%s)", toolMakeCover), nil
	}
	artist, err := t.artist(th)
	if err != nil {
		return "", err
	}
	lyrics, _ := currentLyrics(th)
	style, _ := currentStyle(th)
	req, err := t.c.studio.CoverBrief(t.ctx, studio.CoverBriefRequest{
		SongID: t.songID, Title: th.Song.Title, Artist: th.Song.Artist, Lyrics: lyrics.Body, StyleSummary: style.Summary,
		ArtistLook: artist.Look, Instruction: instruction, Base: &base, Lettering: base.Lettering != "",
		Exclusions: exclusionTexts(th),
	})
	if err != nil {
		return "", err
	}
	req.BaseID = base.ID // the picture that is changed, whatever came back
	if _, err := t.c.paint.Paint(t.ctx, t.songID, req); err != nil {
		return "", err
	}
	t.painted = true
	t.changed()
	counts := "It replaces the song's cover when it is done."
	if base.ID != th.Song.CoverID {
		counts = `It does NOT count yet: the person takes it over with "Use this" once it is done.`
	}
	return fmt.Sprintf("The changed cover is being made (%s %s); its card shows the progress, it takes about a minute. %s",
		req.Summary, writing(req.Lettering), counts), nil
}

// record queues a recording of the text and style that count.
func (t *turn) record(count int) (string, error) {
	if t.recorded {
		return "A recording was already started in this turn; no second one was queued.", nil
	}
	th, err := t.awaitTune()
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
	note := startsWith(th)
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
