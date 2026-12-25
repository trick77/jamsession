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
//	POST   /api/songs/{id}/cancel          Cancel → 204; stops the answer being written, or the song's recordings
//	GET    /api/songs/{id}/events          server-sent events: "changed" whenever the thread should be read again
//	POST   /api/takes/{id}/rating          Rating → 204
//	GET    /api/takes/{id}/audio           the take's MP3, with Range support
//	GET    /api/takes/{id}/download        the same file as an attachment, tagged (title, artist, lyrics)
//	GET    /api/status                     → Status
//
// An error is {"error": "..."} with a status of 400 and above; the text is for the log, the UI shows its own.
package api

import "context"

// NewSong starts a song from its first message.
type NewSong struct {
	Text string `json:"text"`
	// Artist is the name the song goes under; empty for none yet.
	Artist string `json:"artist"`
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
	Title    string `json:"title,omitempty"`
}

// Cancel names what to stop: each button stops only what its label says.
type Cancel struct {
	// What is CancelAnswer or CancelRecording.
	What string `json:"what"`
}

// What a Cancel stops.
const (
	CancelAnswer    = "answer"
	CancelRecording = "recording"
)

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
	// variants; it adds the recording's card to the thread itself.
	Record(ctx context.Context, songID, lyricsID, styleID string, count int) (string, error)
	// Cancel stops the song's queued and running recordings.
	Cancel(ctx context.Context, songID string) error
	// Status says whether the worker answers and how much waits.
	Status(ctx context.Context) Status
}

// AudioName is where a take's MP3 lives, below the data directory. The queue writes it there and stores the name
// with the take; deleting a song removes it by this name even when the row never got it.
func AudioName(takeID string) string { return "audio/" + takeID + ".mp3" }

// Notifier tells whoever watches a song that its thread changed and should be read again. Every part that writes
// to a thread calls it after the write. It never blocks.
type Notifier interface {
	Changed(songID string)
}
