package store

import "time"

// Artist is who a song is by, and what makes them recognisable from song to song. The four texts are prose for the
// reader, in the reader's language; the writing model reads them when it writes for the artist.
//
// Table: artists
type Artist struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Sound is how their music sounds: voice, instruments, mood.
	Sound string `json:"sound"`
	// Look is what their covers look like.
	Look string `json:"look"`
	// Voice is how their lyrics speak: person, tone, subjects.
	Voice string `json:"voice"`
	// Proven is what has worked for them before, kept as short notes.
	Proven string `json:"proven"`
	// Hue is the page colour (0 to 359) while a song of theirs has no cover; -1 for none chosen.
	Hue       int       `json:"hue"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// Album groups songs of one artist.
//
// Table: albums
type Album struct {
	ID        string    `json:"id"`
	ArtistID  string    `json:"artistId"`
	Title     string    `json:"title"`
	CreatedAt time.Time `json:"createdAt"`
}

// named is an artist or an album by its name alone, to find one by it.
//
// Table: -
type named struct{ id, name string }

// Song is one song and its conversation. LyricsID, StyleID, TakeID, CoverID and TuneID name the versions that
// count ("Stand"); empty means none yet, for the tune also none any more.
//
// Table: songs
type Song struct {
	ID       string `json:"id"`
	ArtistID string `json:"artistId"`
	Artist   string `json:"artist"`
	AlbumID  string `json:"albumId"`
	Album    string `json:"album"`
	// Track is the song's place on its album, from 1; 0 for none.
	Track    int    `json:"track"`
	Title    string `json:"title"`
	LyricsID string `json:"lyricsId"`
	StyleID  string `json:"styleId"`
	TakeID   string `json:"takeId"`
	CoverID  string `json:"coverId"`
	// TuneID is the tune new recordings follow; it is always one that is ready.
	TuneID string `json:"tuneId"`
	// Hue is the page colour for the song: its current cover's, else its artist's; -1 for neither. Not stored.
	Hue       int       `json:"hue"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// Lyrics is one version of a song's words, with section tags as the music model reads them.
//
// Table: lyrics
type Lyrics struct {
	ID     string `json:"id"`
	SongID string `json:"songId"`
	// BaseID is the version this one was rewritten from; empty for a first draft.
	BaseID string `json:"baseId"`
	Body   string `json:"body"`
	// Language is the sung language as a code ("de"); empty lets the model detect it.
	Language  string    `json:"language"`
	CreatedAt time.Time `json:"createdAt"`
}

// Style is one version of how a song sounds. Summary is for the reader, Caption for the music model. BPM, Beats
// (per bar) and Seconds are 0, and Keyscale empty, where the model decides.
//
// Table: styles
type Style struct {
	ID      string `json:"id"`
	SongID  string `json:"songId"`
	Summary string `json:"summary"`
	Caption string `json:"caption"`
	// Genre is what a music library files the song under; empty for a style from before genres were kept.
	Genre    string `json:"genre"`
	BPM      int    `json:"bpm"`
	Keyscale string `json:"keyscale"`
	Beats    int    `json:"beats"`
	Seconds  int    `json:"seconds"`
	// SheetID is the style sheet this version was written from; empty for none.
	SheetID   string    `json:"sheetId"`
	CreatedAt time.Time `json:"createdAt"`
}

// Cover statuses.
const (
	CoverQueued    = "queued"
	CoverRunning   = "running"
	CoverDone      = "done"
	CoverFailed    = "failed"
	CoverCancelled = "cancelled"
)

// Cover is one version of a song's picture.
//
// Table: covers
type Cover struct {
	ID     string `json:"id"`
	SongID string `json:"songId"`
	// BaseID is the version this one was edited from; empty for a new picture.
	BaseID string `json:"baseId"`
	// Summary says in the reader's language what the picture shows.
	Summary string `json:"summary"`
	// Prompt is what the image model was given.
	Prompt string `json:"prompt"`
	// Lettering is what the picture should spell; empty for a picture without writing.
	Lettering string `json:"lettering"`
	// Read is what a second look found written on the finished picture; it differs from Lettering when the image
	// model misspelt it.
	Read   string `json:"read"`
	Model  string `json:"model"`
	Status string `json:"status"`
	// File is the picture's name below the data directory; empty until it is fetched.
	File     string `json:"-"`
	HasImage bool   `json:"hasImage"`
	// Hue is the picture's main colour (0 to 359); -1 until it was looked at.
	Hue         int       `json:"hue"`
	CostNanoUSD int64     `json:"costNanoUsd"`
	Error       string    `json:"-"`
	CreatedAt   time.Time `json:"createdAt"`
}

// Tune statuses.
const (
	// TuneListening is a tune whose recording waits to be listened to or is being listened to.
	TuneListening = "listening"
	TuneReady     = "ready"
	// TuneFailed is a tune nothing could be heard in, TuneCancelled one whose listening the person stopped.
	TuneFailed    = "failed"
	TuneCancelled = "cancelled"
)

// Tune is a recording of an existing song that was dropped on this one: new recordings follow its melody, in the
// song's own style and with its own lyrics. BPM, Beats (per bar) and Seconds are 0, and Keyscale empty, where the
// listening did not tell.
//
// Table: tunes
type Tune struct {
	ID     string `json:"id"`
	SongID string `json:"songId"`
	// Name is the dropped file's name, for the reader.
	Name   string `json:"name"`
	Status string `json:"status"`
	// File is the dropped audio's name below the data directory; empty once the listening ended.
	File string `json:"-"`
	// Score is the melody in ABC notation, for the music model alone; empty until the tune is ready.
	Score    string `json:"-"`
	HasScore bool   `json:"hasScore"`
	BPM      int    `json:"bpm"`
	Keyscale string `json:"keyscale"`
	Beats    int    `json:"beats"`
	// Seconds is the length of the dropped recording.
	Seconds float64 `json:"seconds"`
	// Octaves moves the sung line by whole octaves, -2 to 2; 0 leaves it where the recording has it.
	Octaves int `json:"octaves"`
	// Error is for the log, never for the reader.
	Error     string    `json:"-"`
	CreatedAt time.Time `json:"createdAt"`
}

// Source is a page a style sheet was written from.
//
// Table: -
type Source struct {
	Title string `json:"title"`
	URL   string `json:"url"`
}

// Sheet kinds: what a reference is.
const (
	SheetArtist = "artist"
	SheetSong   = "song"
	SheetGenre  = "genre"
)

// Sheet is a reference: how a named song, artist or genre sounds, looked up once and written down, and for a song
// its words where they were looked up. It belongs to no song: every song finds it again by its Key.
//
// Table: sheets
type Sheet struct {
	ID string `json:"id"`
	// SongID is the song it was first looked up for; empty for none, or once that song is gone.
	SongID string `json:"songId"`
	// Kind is SheetArtist, SheetSong or SheetGenre; empty for a sheet from before kinds were kept.
	Kind string `json:"kind"`
	// Name is what was looked up, as the reader would say it ("Autobahn by Kraftwerk").
	Name string `json:"name"`
	// Key is the name as two spellings of it compare equal (SheetKey). Aliases are the keys of other wordings that
	// were asked for and led here.
	Key     string   `json:"-"`
	Aliases []string `json:"-"`
	// Summary is the sound for the reader, without studio words; empty while only the words were looked up.
	Summary string `json:"summary"`
	// Traits is the same for the writing model: English, concrete, and without any artist or song name.
	Traits string `json:"traits"`
	// Known says the writing model knew the thing well enough to describe it. Sources are the pages it was read up
	// on instead; none for a sheet written from what the model knows.
	Known   bool     `json:"known"`
	Sources []Source `json:"sources"`
	// Lyrics are the words of a song that exists, LyricsSource the page they came from; empty while not looked up.
	Lyrics         string `json:"lyrics"`
	LyricsLanguage string `json:"lyricsLanguage"`
	LyricsSource   string `json:"lyricsSource"`
	// Saved pins the reference to the start page.
	Saved bool `json:"saved"`
	// Songs is how many songs have a style written from it. Read only.
	Songs     int       `json:"songs"`
	UsedAt    time.Time `json:"usedAt"`
	CreatedAt time.Time `json:"createdAt"`
}

// Ideas is one set of song ideas for the start page, each a sentence a song can begin from.
//
// Table: ideas
type Ideas struct {
	// Seq counts the sets up: a later set has a higher one.
	Seq       int64     `json:"seq"`
	Texts     []string  `json:"ideas"`
	CreatedAt time.Time `json:"createdAt"`
}

// Recording statuses.
const (
	RecordingQueued    = "queued"
	RecordingRunning   = "running"
	RecordingDone      = "done"
	RecordingFailed    = "failed"
	RecordingCancelled = "cancelled"
)

// Recording is one request to record a song from a lyrics and a style version; it yields one take per variant.
//
// Table: recordings
type Recording struct {
	ID       string `json:"id"`
	SongID   string `json:"songId"`
	LyricsID string `json:"lyricsId"`
	StyleID  string `json:"styleId"`
	Status   string `json:"status"`
	// Error is for the log, never for the reader.
	Error      string    `json:"-"`
	CreatedAt  time.Time `json:"createdAt"`
	FinishedAt time.Time `json:"finishedAt"`
	// SourceTakeID and KeepSeconds make this a recording "from here on": its takes keep that much of the source
	// take's beginning and record the rest again. Empty and 0 for a recording from scratch.
	SourceTakeID string  `json:"sourceTakeId"`
	KeepSeconds  float64 `json:"keepSeconds"`
	// Model is the music model that recorded the takes, as the worker names it; empty while unknown.
	Model string `json:"model"`
	// TuneID is the tune the takes follow; empty for none. A queued recording whose tune is still listened to waits
	// for it.
	TuneID string `json:"tuneId"`
	// TuneOctaves is the tune's Octaves as they were when the recording started; 0 while it is queued.
	TuneOctaves int `json:"tuneOctaves"`
	// Led is the take of this recording that the queue itself made the song's current one; empty when it made
	// none, or when the user has chosen a take since.
	Led   string `json:"-"`
	Takes []Take `json:"takes"`
}

// How far the listening for a take's lines is.
const (
	AlignNone    = ""
	AlignQueued  = "queued"
	AlignRunning = "running"
	AlignDone    = "done"
	AlignFailed  = "failed"
)

// What the listening found for a line.
const (
	// LineSure is a line heard where it stands.
	LineSure = "sure"
	// LineUnsure is a line placed on weak evidence.
	LineUnsure = "unsure"
	// LineUnsung is a line the take does not sing; it has no time.
	LineUnsung = "unsung"
)

// Line is one sung line of the text in a take.
//
// Table: -
type Line struct {
	// Index is the line's number in the text, counted from 0 over all its lines, headings and blank ones included.
	Index int    `json:"index"`
	Text  string `json:"text"`
	// Section is the heading the line stands under ("Verse 1").
	Section string `json:"section"`
	// Backing is a line in parentheses, sung behind the lead.
	Backing bool   `json:"backing"`
	State   string `json:"state"`
	// Start and End are seconds into the take; both 0 for an unsung line.
	Start float64 `json:"start"`
	End   float64 `json:"end"`
}

// Take statuses.
const (
	TakeQueued  = "queued"
	TakeRunning = "running"
	TakeDone    = "done"
	TakeFailed  = "failed"
)

// Take is one variant of a recording.
//
// Table: takes
type Take struct {
	ID          string `json:"id"`
	RecordingID string `json:"recordingId"`
	SongID      string `json:"songId"`
	Seed        int64  `json:"seed"`
	// WorkerRef is the worker's id for the take.
	WorkerRef string `json:"-"`
	Status    string `json:"status"`
	// Stage and Fraction say how far a running take is.
	Stage    string  `json:"stage"`
	Fraction float64 `json:"fraction"`
	// Plan is the music model's plan as JSON (tempo, key, metre, length, language).
	Plan    string  `json:"plan"`
	Seconds float64 `json:"seconds"`
	// Rating is 1 kept, -1 dropped, 0 unrated.
	Rating int `json:"rating"`
	// Reason says in plain words why this take is shown first.
	Reason string `json:"reason"`
	// Align is how far the listening for the lines is; Lines its result, in the order of the text.
	Align string `json:"align"`
	Lines []Line `json:"lines"`
	// Fidelity is the share of the text's lines the take sings, Extra the share of its sung words that are not in
	// the text; both 0 to 1, -1 while unknown.
	Fidelity float64 `json:"fidelity"`
	Extra    float64 `json:"extra"`
	// Audio is the file's name below the data directory; empty until it is fetched.
	Audio     string    `json:"-"`
	HasAudio  bool      `json:"hasAudio"`
	Error     string    `json:"-"`
	CreatedAt time.Time `json:"createdAt"`
}

// Item kinds.
const (
	ItemUser      = "user"
	ItemAssistant = "assistant"
	ItemNames     = "names"
	ItemLyrics    = "lyrics"
	ItemStyle     = "style"
	ItemRecording = "recording"
	ItemNote      = "note"
	ItemCover     = "cover"
	ItemSheet     = "sheet"
	ItemTune      = "tune"
)

// Item is one entry of a song's thread: something said, or a card. Ref names the row a card shows (lyrics, style,
// recording, cover, sheet, tune). Data is JSON by kind, or empty:
//
//	user       {"marks": [api.Mark]}
//	assistant  {"suggestions": ["...", ...]}   at most three next things to say
//	names      {"what": "title" | "artist", "names": ["...", ...]}
//	note       {"fix": "...", "marks": [api.Mark]}   the message to send when the user accepts the proposed fix
//
// Table: items
type Item struct {
	ID        string    `json:"id"`
	SongID    string    `json:"songId"`
	Seq       int       `json:"seq"`
	Kind      string    `json:"kind"`
	Text      string    `json:"text"`
	Ref       string    `json:"ref"`
	Data      string    `json:"data"`
	CreatedAt time.Time `json:"createdAt"`
}

// Exclusion is something a song must never have ("kein Autotune"). SongID empty holds for every song.
//
// Table: exclusions
type Exclusion struct {
	ID        string    `json:"id"`
	SongID    string    `json:"songId"`
	Text      string    `json:"text"`
	CreatedAt time.Time `json:"createdAt"`
}

// Run records one language-model call: which model wrote what under which prompt version, for later comparison.
//
// Table: runs
type Run struct {
	ID           string    `json:"id"`
	SongID       string    `json:"songId"`
	Role         string    `json:"role"`
	Model        string    `json:"model"`
	Prompt       string    `json:"prompt"`
	InputTokens  int       `json:"inputTokens"`
	OutputTokens int       `json:"outputTokens"`
	CostNanoUSD  int64     `json:"costNanoUsd"`
	Millis       int64     `json:"ms"`
	CreatedAt    time.Time `json:"createdAt"`
}

// ArtistPage is an artist with everything their page shows.
//
// Table: -
type ArtistPage struct {
	Artist Artist  `json:"artist"`
	Albums []Album `json:"albums"`
	Songs  []Song  `json:"songs"`
}

// Thread is a song with everything its page shows.
//
// Table: -
type Thread struct {
	Song       Song        `json:"song"`
	Items      []Item      `json:"items"`
	Lyrics     []Lyrics    `json:"lyrics"`
	Styles     []Style     `json:"styles"`
	Recordings []Recording `json:"recordings"`
	Covers     []Cover     `json:"covers"`
	Tunes      []Tune      `json:"tunes"`
	// Sheets are the style sheets the thread's cards show.
	Sheets     []Sheet     `json:"sheets"`
	Exclusions []Exclusion `json:"exclusions"`
	// Answering is true while an answer to the song's last message is being written or waits its turn. Not
	// stored: the HTTP layer sets it from the conversation, so it is false again after a restart.
	Answering bool `json:"answering"`
}
