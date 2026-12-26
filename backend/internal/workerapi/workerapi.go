// Package workerapi is the contract between the app and the worker on the Mac: plain HTTP and JSON in the LAN, the
// app calls, the worker answers. The worker holds no state of its own; a take's id is the music service's.
//
//	GET  /v1/info                  → Info
//	POST /v1/takes                 RecordRequest → RecordResponse
//	GET  /v1/takes/{id}            → Take
//	POST /v1/takes/{id}/stop       → Take
//	GET  /v1/takes/{id}/audio.mp3  → the finished take as MP3, 320 kbit/s
//	POST /v1/tunes                 an audio file's bytes → Tune
//
// An error is a status of 400 and above with an Error body. 503 means the music service is not ready or not
// running: the app keeps the job and asks again.
package workerapi

import "net/http"

// Routes.
const (
	PathInfo  = "/v1/info"
	PathTakes = "/v1/takes"
	// PathTunes is the route that listens to a recording of an existing song and writes its melody down: POST with
	// the audio file's bytes, Content-Type as the file's, answers a Tune. The call lasts as long as the listening
	// does, minutes. The worker keeps nothing: it hands the file to the music service, has it transcribed and
	// removes it there again, so an answer that got lost is asked for again.
	//
	// 503 also says that the Mac is busy; where the worker can tell, it comes before the file is read, so that a
	// request with "Expect: 100-continue" does not send it. StatusNoTunes, StatusTuneTooLarge and StatusNoTune are
	// what asking again does not change.
	PathTunes = "/v1/tunes"
)

// What a recording to listen to is turned down with for good.
const (
	// StatusNoTunes says this worker cannot transcribe (Info.Tunes is false).
	StatusNoTunes = http.StatusNotImplemented
	// StatusTuneTooLarge says the file has more than MaxTuneBytes.
	StatusTuneTooLarge = http.StatusRequestEntityTooLarge
	// StatusNoTune says nothing can follow this file: not audio, longer than MaxTuneSeconds, without a melody to
	// write down, or with one so dense that its score has more than MaxScoreBytes: every recording after it would be
	// refused for its size. The Error body says which, for the log.
	StatusNoTune = http.StatusUnprocessableEntity
)

// Limits of a recording to listen to.
const (
	// MaxTuneSeconds is the longest song the music service can follow.
	MaxTuneSeconds = 360
	// MaxTuneBytes is the largest file taken: room for MaxTuneSeconds of uncompressed audio.
	MaxTuneBytes = 100 << 20
)

// What fits into one RecordRequest.
const (
	// MaxText is the most characters the music service takes for Caption and Lyrics together.
	MaxText = 4096
	// MaxRequestBytes is the largest JSON request the music service takes.
	MaxRequestBytes = 64000
	// MaxScoreBytes is the largest score a recording can follow, as a JSON string and in every octave: what
	// MaxRequestBytes leaves beside the largest text, at 6 bytes for each character (JSON may write one as \u003c), and
	// 1 KiB for the other fields. 38,400 bytes; a song of four minutes has a score of about 3,100.
	MaxScoreBytes = MaxRequestBytes - 6*MaxText - 1<<10
)

// MaxOctaves is how far RecordRequest.Octaves goes, up and down.
const MaxOctaves = 2

// Tune is what the listening found in a recording. A field the score does not give is zero.
type Tune struct {
	// Score is the song in ABC notation, as RecordRequest.Score takes it; never empty, never above MaxScoreBytes.
	Score string `json:"score"`
	BPM   int    `json:"bpm,omitempty"`
	// Keyscale as in RecordRequest.
	Keyscale string `json:"keyscale,omitempty"`
	// Beats per bar.
	Beats int `json:"beats,omitempty"`
	// Seconds is the length of the recording.
	Seconds float64 `json:"seconds,omitempty"`
}

// TakePath is the route of one take.
func TakePath(id string) string { return PathTakes + "/" + id }

// StopPath is the route that stops a take.
func StopPath(id string) string { return TakePath(id) + "/stop" }

// AudioPath is the route of a take's MP3.
func AudioPath(id string) string { return TakePath(id) + "/audio.mp3" }

// LinesPath is the route that listens for a take's lines: POST with an AlignRequest answers an Alignment. The
// call lasts as long as the listening does, minutes; the worker does one at a time and keeps nothing, so an
// answer that got lost is asked for again.
func LinesPath(id string) string { return TakePath(id) + "/lines" }

// RetakePath is the route that records a take again from a point on: POST with a RetakeRequest answers a
// RecordResponse with the new takes.
func RetakePath(id string) string { return TakePath(id) + "/retake" }

// AlignRequest asks where the lines of a text are sung in a take.
type AlignRequest struct {
	// Lyrics as the take was recorded from, headings included.
	Lyrics string `json:"lyrics"`
	// Language of the vocals as a code ("de"), or "auto" for the aligner to find it.
	Language string `json:"language"`
}

// Line states.
const (
	LineSure   = "sure"
	LineUnsure = "unsure"
	LineUnsung = "unsung"
)

// Alignment is what the listening found.
type Alignment struct {
	// Fidelity is the share of the text's lines that are sung, Extra the share of the sung words that are not in
	// the text; both 0 to 1.
	Fidelity float64 `json:"fidelity"`
	Extra    float64 `json:"extra"`
	Lines    []Line  `json:"lines"`
}

// Line is one sung line of the text.
type Line struct {
	// Index is the line's number in the lyrics, from 0, headings and blank lines counted.
	Index   int    `json:"index"`
	Text    string `json:"text"`
	Section string `json:"section,omitempty"`
	// Backing is a line in parentheses.
	Backing bool   `json:"backing,omitempty"`
	State   string `json:"state"`
	// Start and End in seconds; left out for an unsung line.
	Start float64 `json:"start,omitempty"`
	End   float64 `json:"end,omitempty"`
}

// RetakeRequest asks for Count new takes that keep the first Seconds of a take and record the rest again.
type RetakeRequest struct {
	// Seconds of the take's beginning to keep; the music service rounds down to its own grid.
	Seconds float64 `json:"seconds"`
	// Seed of the first new take, the next ones count up from it; 0 draws one.
	Seed int64 `json:"seed,omitempty"`
	// Count is the number of takes, 1 to 8; 0 means 1.
	Count int `json:"count,omitempty"`
	// Key as in RecordRequest.
	Key string `json:"key,omitempty"`
}

// Error is the body of a failed request.
type Error struct {
	Error string `json:"error"`
}

// Info says who answers and whether it can record.
type Info struct {
	// Name is the worker's host name, Version its build.
	Name    string `json:"name"`
	Version string `json:"version"`
	// Ready is false while the music service is down or still loads its model.
	Ready bool `json:"ready"`
	// Busy is true while a take is being recorded, by this app or anything else on the Mac.
	Busy bool `json:"busy"`
	// Model is the music model the service has loaded ("yue2", "flash").
	Model string `json:"model"`
	// Lines says whether the worker can listen for lines: the aligner is installed next to it.
	Lines bool `json:"lines"`
	// Tunes says whether the music service can write a recording's melody down: SheetSage2 is set up next to it.
	Tunes bool `json:"tunes"`
}

// RecordRequest asks for Count takes of one song. Zero values leave a field to the music model.
type RecordRequest struct {
	// Caption says how the song sounds; required.
	Caption string `json:"caption"`
	// Lyrics with section tags; empty for an instrumental.
	Lyrics string `json:"lyrics"`
	// Seconds is the wanted length.
	Seconds int `json:"seconds,omitempty"`
	BPM     int `json:"bpm,omitempty"`
	// Keyscale as the music service spells it ("A minor", "B♭ major").
	Keyscale string `json:"keyscale,omitempty"`
	// Beats per bar.
	Beats int `json:"beats,omitempty"`
	// Language of the vocals as a code ("de").
	Language string `json:"language,omitempty"`
	// Score is what the takes follow, in ABC notation: the melody comes from it, the chords are chosen anew (the
	// worker strips the chord names). Empty leaves the melody to the music model. With a Score the worker leaves out
	// BPM, Keyscale and Beats: the score has its own, and a value beside it would win. Seconds still counts, up to
	// MaxTuneSeconds, and the app sends the tune's own: a shorter one ends the take in the middle of the melody, and
	// without one the music model picks a length of its own, not the score's.
	Score string `json:"score,omitempty"`
	// Octaves moves the score's vocal line by whole octaves, -MaxOctaves to MaxOctaves; 0 leaves it. The worker moves
	// the notes itself: not every music model can. It means nothing without a Score.
	Octaves int `json:"octaves,omitempty"`
	// Seed of the first take, the next ones count up from it; 0 draws one.
	Seed int64 `json:"seed,omitempty"`
	// Count is the number of takes, 1 to 8; 0 means 1.
	Count int `json:"count,omitempty"`
	// Key names the request. A request repeated with a key the worker has seen starts nothing and gets the first
	// answer again: the app repeats a request whose answer it lost, and must not get the takes twice. Empty: no
	// such protection. The worker forgets keys when it restarts.
	Key string `json:"key,omitempty"`
}

// RecordResponse lists the takes a request started, in order.
type RecordResponse struct {
	Takes []Take `json:"takes"`
}

// Take statuses.
const (
	StatusQueued  = "queued"
	StatusRunning = "running"
	StatusDone    = "done"
	StatusFailed  = "failed"
	// StatusStopped is a take ended on request; what was recorded is kept.
	StatusStopped = "stopped"
)

// Stages of a running take.
const (
	StagePlan   = "plan"
	StageMusic  = "music"
	StagePolish = "polish"
)

// Take is one take as the worker sees it.
type Take struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Seed   int64  `json:"seed"`
	// Stage and Fraction (0 to 1) say how far a running take is; Fraction is 0 where the stage cannot count.
	Stage    string  `json:"stage,omitempty"`
	Fraction float64 `json:"fraction,omitempty"`
	// Plan is what the music model decided, once it has.
	Plan *Plan `json:"plan,omitempty"`
	// Seconds is the length of the audio so far.
	Seconds float64 `json:"seconds,omitempty"`
	// Error says why a take failed.
	Error string `json:"error,omitempty"`
}

// Plan is the music model's plan for a take.
type Plan struct {
	BPM      int     `json:"bpm"`
	Keyscale string  `json:"keyscale"`
	Beats    int     `json:"beats"`
	Seconds  float64 `json:"seconds"`
	Language string  `json:"language"`
	Caption  string  `json:"caption"`
}
