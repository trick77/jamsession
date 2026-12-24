// Package tags writes the ID3v2 tag of an MP3: what a player shows for a take that leaves the app.
package tags

import (
	"errors"
	"io"
)

// Tags is what a file says about itself. Empty fields are left out.
type Tags struct {
	Title  string
	Artist string
	Album  string
	// Track is the position on the album, 0 for none.
	Track int
	Genre string
	// Lyrics is the plain text, lines separated by "\n".
	Lyrics string
	// Language of the lyrics as an ISO 639-2 code ("deu", "eng"); empty means "und".
	Language string
	// Cover is a JPEG or PNG image, CoverMIME its type ("image/jpeg").
	Cover     []byte
	CoverMIME string
	// Synced is the lyrics with times, in order; it becomes a SYLT frame.
	Synced []Synced
}

// Synced is one fragment of timed lyrics: a word, or a whole line. Text starts with "\n" where a new line begins.
type Synced struct {
	Text string
	// Millis from the start of the audio.
	Millis uint32
}

// Write copies the MP3 from src to dst with t as its tag. A tag src already carries is replaced.
func Write(dst io.Writer, src io.Reader, t Tags) error {
	return errors.New("tags: not implemented")
}
