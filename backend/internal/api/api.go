// Package api holds what the app's parts agree on: the JSON the UI sends, and the interfaces by which the HTTP
// layer, the conversation and the recording queue reach each other. Each part is built and tested against these
// alone.
//
// The HTTP API, all JSON under /api:
//
//	GET    /api/songs                      → []store.Song
//	POST   /api/songs                      NewSong → store.Song (201); the first message starts the conversation
//	GET    /api/songs/{id}                 → store.Thread
//	DELETE /api/songs/{id}                 → 204
//	POST   /api/songs/{id}/messages        Message → 202; the answer arrives in the thread
//	POST   /api/songs/{id}/use             Use → store.Song
//	POST   /api/songs/{id}/tune            an audio file's bytes → store.Tune (202); a recording of an existing song
//	                                       whose melody new recordings follow. Its name comes in the header
//	                                       X-File-Name, encoded as in a URL (encodeURIComponent). The tune's card
//	                                       appears in the thread, the listening happens in the background; 413 for
//	                                       a file above workerapi.MaxTuneBytes, 415 for one that is not audio, 409
//	                                       for one still arriving when its waiting was cancelled (NewSong.Tune), 400
//	                                       for one that broke off
//	POST   /api/songs/{id}/tune/octaves    Octaves → store.Tune; moves the sung line of the song's current tune, for
//	                                       recordings that start from now on; 409 when the song has none
//	POST   /api/songs/{id}/cancel          Cancel → 204; stops the answer, the song's recordings, its covers, or the
//	                                       listening to one of its tunes or to all of them
//	GET    /api/songs/{id}/events          server-sent events: "changed" whenever the thread should be read again
//	POST   /api/takes/{id}/rating          Rating → 204
//	GET    /api/takes/{id}/audio           the take's MP3, with Range support
//	GET    /api/takes/{id}/download        the same file as an attachment, tagged (title, artist, album, lyrics,
//	                                       sung lines with times, cover)
//	GET    /api/covers/{id}/image          the cover's picture; it never changes, so it may be cached for good
//	GET    /api/artists                    → []store.Artist
//	GET    /api/artists/{id}               → store.ArtistPage
//	POST   /api/artists/{id}/change        ArtistChange → store.Artist; answers when the profile is rewritten
//	GET    /api/sheets                     → []store.Sheet, every reference; ?pinned=1 for the pinned ones
//	POST   /api/sheets/{id}/save           Save → 204; pins it to the start page or takes that back
//	POST   /api/sheets/{id}/readup         → store.Sheet; answers when it is read up on the web and written
//	                                       again; 409 without a web search, 422 when the search found nothing
//	DELETE /api/sheets/{id}                → 204
//	GET    /api/status                     → Status
//
// An error is {"error": "..."} with a status of 400 and above; the text is for the log, the UI shows its own.
package api

import (
	"context"
	"errors"
	"io"
)

// HeaderFileName carries the name of a dropped file, encoded as in a URL: a header takes no umlauts.
const HeaderFileName = "X-File-Name"

// What a Recorder turns a retake down with; the caller says so instead of failing.
var (
	// ErrNoTake is a take nothing can be recorded on from: not the song's, not finished, or without audio.
	ErrNoTake = errors.New("no finished take of the song by that id")
	// ErrOutside is a point to record on from that does not lie inside the take.
	ErrOutside = errors.New("the point lies outside the take")
	// ErrNoRetake is a take whose music model cannot continue from a point.
	ErrNoRetake = errors.New("the music model cannot continue this take from a point")
)

// NewSong starts a song from its first message.
type NewSong struct {
	Text string `json:"text"`
	// Artist is the name the song goes under; empty for none yet.
	Artist string `json:"artist"`
	// Tune says that a tune is dropped on the song right after it is made (POST /api/songs/{id}/tune): the first
	// recording waits for that file, and then for the listening, instead of starting at once. A file that never
	// comes must not hold the recording back for good.
	Tune bool `json:"tune,omitempty"`
}

// Message is something the user says in a song's thread.
type Message struct {
	Text  string `json:"text"`
	Marks []Mark `json:"marks,omitempty"`
}

// Mark points at something the message is about, so the user need not describe it.
type Mark struct {
	// Kind is "line" (a lyric line) or "moment" (a position in a take).
	Kind string `json:"kind"`
	// Ref is the lyrics version or the take.
	Ref string `json:"ref"`
	// Line counts the sung lines of the lyrics from 1, section tags not counted.
	Line int `json:"line,omitempty"`
	// Seconds into the take.
	Seconds float64 `json:"seconds,omitempty"`
	// Label is what the composer showed ("Strophe 2, Zeile 3").
	Label string `json:"label"`
}

// Mark kinds.
const (
	MarkLine   = "line"
	MarkMoment = "moment"
)

// Use takes a version over as the song's current one, or names the song. Exactly one field is set.
type Use struct {
	LyricsID string `json:"lyricsId,omitempty"`
	StyleID  string `json:"styleId,omitempty"`
	TakeID   string `json:"takeId,omitempty"`
	CoverID  string `json:"coverId,omitempty"`
	// TuneID is a tune that is ready; any other is 404.
	TuneID string `json:"tuneId,omitempty"`
	// NoTune takes the current tune off the song: {"noTune": true}. An empty tuneId says nothing, like every other
	// empty field here.
	NoTune bool   `json:"noTune,omitempty"`
	Title  string `json:"title,omitempty"`
}

// Octaves moves the sung line of the song's current tune by whole octaves, -2 to 2; 0 puts it back where the dropped
// recording has it. Not a field of Use: it takes no version over, and its 0 says something.
type Octaves struct {
	Octaves int `json:"octaves"`
}

// Cancel names what to stop: each button stops only what its label says.
type Cancel struct {
	// What is CancelAnswer, CancelRecording, CancelCover or CancelTune.
	What string `json:"what"`
	// TuneID, only with CancelTune, stops the listening to that one tune: {"what": "tune", "tuneId": "…"}. One no
	// longer listened to is stopped already: 204. Left out, it means every tune of the song still listened to, and the
	// file expected from NewSong.Tune too, which has no id yet.
	TuneID string `json:"tuneId,omitempty"`
}

// What a Cancel stops.
const (
	CancelAnswer    = "answer"
	CancelRecording = "recording"
	CancelCover     = "cover"
	CancelTune      = "tune"
)

// ArtistChange says in the user's words what should change about an artist ("klingt rauer, mehr Gitarre").
type ArtistChange struct {
	Text string `json:"text"`
}

// What reading a reference up on the web is turned down with.
var (
	// ErrNoSearch says there is no web search here.
	ErrNoSearch = errors.New("no web search")
	// ErrNothingFound says the web search found no page, or did not work.
	ErrNothingFound = errors.New("the web search found nothing")
)

// Save pins a reference to the start page, or takes that back.
type Save struct {
	Saved bool `json:"saved"`
}

// Rating keeps (1), drops (-1) or unrates (0) a take.
type Rating struct {
	Rating int `json:"rating"`
}

// Status is what the app can do right now.
type Status struct {
	// Worker is "ready", "busy", "loading" (the music service is starting) or "away" (the Mac does not answer).
	Worker string `json:"worker"`
	// Model is the music model the worker has loaded; empty while away.
	Model string `json:"model"`
	// Waiting counts the recordings queued or running.
	Waiting int `json:"waiting"`
	// Tunes says that the worker can listen to a tune; false while away.
	Tunes bool `json:"tunes"`
}

// Worker states.
const (
	WorkerReady   = "ready"
	WorkerBusy    = "busy"
	WorkerLoading = "loading"
	WorkerAway    = "away"
)

// Talker is the conversation: it answers what the user says by writing into the song's thread.
type Talker interface {
	// Say takes a message the user sent. It stores the message, returns, and answers in the background; an error
	// means the message was not taken. One answer per song at a time: a message that arrives while an answer is
	// being written waits for it.
	Say(ctx context.Context, songID string, msg Message) error
	// Cancel stops the answer being written for the song, if any, and returns once it has ended: nothing of that
	// turn is written or queued afterwards. What it already put into the thread stays.
	Cancel(songID string)
	// Answering reports whether an answer for the song is being written or waits its turn.
	Answering(songID string) bool
}

// Recorder is the recording queue.
type Recorder interface {
	// Record queues takes of the song from those versions and returns the recording's id. count is the number of
	// variants; it adds the recording's card to the thread itself. The takes follow the song's current tune if it
	// has one, which is always ready; they are then as long as the tune, whatever length the style names. A song
	// without one whose dropped tune is still listened to: the recording waits for that tune and follows it. When the
	// listening fails or is cancelled it follows the tune the song has by then, or none.
	Record(ctx context.Context, songID, lyricsID, styleID string, count int) (string, error)
	// Retake queues takes that keep the first seconds of that take and record the rest again, from the versions
	// the take was recorded from, and returns the new recording's id. It adds the recording's card itself.
	// ErrNoTake, ErrOutside and ErrNoRetake are its refusals.
	Retake(ctx context.Context, songID, takeID string, seconds float64, count int) (string, error)
	// Cancel stops the song's queued and running recordings.
	Cancel(ctx context.Context, songID string) error
	// Status says whether the worker answers and how much waits.
	Status(ctx context.Context) Status
}

// CoverRequest asks for a picture. The conversation has it written by the studio and hands it on.
type CoverRequest struct {
	// BaseID is the cover to edit; empty paints a new picture.
	BaseID string
	// Summary says in the reader's language what the picture shows.
	Summary string
	// Prompt is for the image model: the whole picture for a new one, only the change for an edit.
	Prompt string
	// Lettering is what the picture should spell; empty for a picture without writing.
	Lettering string
}

// Painter makes covers in the background, one at a time.
type Painter interface {
	// Paint queues a cover for the song, adds its card to the thread and returns its id. When the picture is
	// there it is looked at once (what is written on it, its main colour), and it becomes the song's cover if
	// the song has none or if the cover it was edited from is the current one.
	Paint(ctx context.Context, songID string, req CoverRequest) (string, error)
	// Cancel stops the song's queued and running covers.
	Cancel(ctx context.Context, songID string) error
}

// What a Listener turns a dropped file down with.
var (
	// ErrNotAudio is a dropped file that is no audio, by its type and its name.
	ErrNotAudio = errors.New("not an audio file")
	// ErrDropCancelled is an expected file that arrived after Cancel had ended the waiting for it.
	ErrDropCancelled = errors.New("the song goes on without the file")
)

// Listener listens to tunes in the background, one at a time: it has the worker write down the melody of a recording
// that was dropped on a song.
type Listener interface {
	// Listen keeps the file until the worker has heard it, adds the tune's card to the thread and returns the tune's
	// id. name is the file's name as dropped, mime its type, which may be empty. It reads the file to its end before
	// it returns; an error of the reader comes back as it is, ErrNotAudio is its own refusal.
	//
	// When the listening ends the tune becomes the song's current one, also in the place of another: the newest drop
	// takes over. The recordings that waited for it start; after a listening that failed they follow the song's
	// current tune, or none when it has none, and a note in the thread says why it failed. A Mac that is away or busy
	// only makes it last longer. The file is removed however it ends.
	Listen(ctx context.Context, songID, name string, file io.Reader, mime string) (tuneID string, err error)
	// Cancel stops the listening to the song's tune of that id and removes its file; none by that id still listened to
	// is no error. The tune reads as cancelled, and the recordings that waited for it start as after a listening that
	// failed. An empty tuneID stops the listening to all of the song's tunes, and a file that is expected is not waited
	// for any more.
	Cancel(ctx context.Context, songID, tuneID string) error
	// Expect says that a file is about to be dropped on the song (NewSong.Tune): until Listen has taken it, Await
	// waits for it. An upload that does not begin within a minute is no longer expected.
	Expect(songID string)
	// Expected reports whether a file is expected and not taken yet.
	Expected(songID string) bool
	// Await returns once no file is expected for the song any more: its tune is stored, so that Record waits for the
	// listening, or it was refused or never came. At once when none is expected; an error is ctx's own.
	Await(ctx context.Context, songID string) error
}

// Artists rewrites an artist's profile from what the user says about it.
type Artists interface {
	// Change answers when the profile is rewritten and stored.
	Change(ctx context.Context, artistID, text string) error
}

// ImageRequest asks the image service for one picture.
type ImageRequest struct {
	Prompt string
	// Lettering is true when the picture must spell something: the service then uses its model that can write.
	Lettering bool
	// Base and BaseMime are the picture to edit; nil paints a new one.
	Base     []byte
	BaseMime string
}

// Image is a finished picture. Mime is "image/jpeg", "image/png" or "image/webp".
type Image struct {
	Data        []byte
	Mime        string
	Model       string
	CostNanoUSD int64
}

// Imager is the image service.
type Imager interface {
	Make(ctx context.Context, req ImageRequest) (Image, error)
}

// Looker looks at a finished cover: what is written on it (empty for nothing) and its main colour as a hue from
// 0 to 359. lettering is what it should spell, to compare against.
type Looker interface {
	Look(ctx context.Context, songID string, img []byte, mime, lettering string) (read string, hue int, err error)
}

// SearchResult is one page a web search found.
type SearchResult struct {
	Title   string
	URL     string
	Content string
}

// Searcher is the web search.
type Searcher interface {
	Search(ctx context.Context, query string) ([]SearchResult, error)
}

// Fetcher reads a web page in full: a search gives only an extract of each page it finds.
type Fetcher interface {
	// Fetch returns the page's text.
	Fetch(ctx context.Context, url string) (string, error)
}

// CoverName is where a cover's picture lives, below the data directory. ext is "jpg", "png" or "webp".
func CoverName(coverID, ext string) string { return "covers/" + coverID + "." + ext }

// AudioName is where a take's MP3 lives, below the data directory. The queue writes it there and stores the name
// with the take; deleting a song removes it by this name even when the row never got it.
func AudioName(takeID string) string { return "audio/" + takeID + ".mp3" }

// TuneName is where a dropped recording waits to be listened to, below the data directory. ext is the file's own,
// without the dot. A file there that no tune still listened to names is left over and may go.
func TuneName(tuneID, ext string) string { return "tunes/" + tuneID + "." + ext }

// IdeaSet is what the start page offers to tap: sentences a song can begin from.
//
//	GET /api/ideas              the newest set at once
//	GET /api/ideas?after={seq}  the same once a set newer than seq is there, or the writing ended without one
type IdeaSet struct {
	// Seq counts the sets up; 0 while there is none yet.
	Seq   int64    `json:"seq"`
	Ideas []string `json:"ideas"`
	// Refreshing says a newer set is being written: ask again with after=Seq and show these meanwhile.
	Refreshing bool `json:"refreshing"`
}

// Ideas suggests what a new song could be about.
type Ideas interface {
	// Current is the newest set, at once. The call counts as the app being opened: where the newest set is old, or
	// there is none, a new one starts being written.
	Current(ctx context.Context) (IdeaSet, error)
	// After is the newest set once it is newer than seq or nothing is being written any more. It starts no writing.
	After(ctx context.Context, seq int64) (IdeaSet, error)
}

// Notifier tells whoever watches a song that its thread changed and should be read again. Every part that writes
// to a thread calls it after the write. It never blocks.
type Notifier interface {
	Changed(songID string)
}
