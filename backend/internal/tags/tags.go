// Package tags writes the ID3v2 tag of an MP3: what a player shows for a take that leaves the app.
package tags

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
)

// Tags is what a file says about itself. Empty fields are left out.
type Tags struct {
	Title  string
	Artist string
	Album  string
	// Track is the position on the album, 0 for none.
	Track int
	Genre string
	// Year the recording was made, 0 for none.
	Year int
	// BPM is the tempo, 0 for unknown.
	BPM int
	// Key is the musical key as the format spells it: the note, "b" or "#", and "m" for minor ("F#m").
	Key string
	// Millis is how long the audio is, 0 for unknown.
	Millis int64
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

const (
	headerSize = 10
	// id3v1Size is the fixed length of the old tag at the end of a file.
	id3v1Size = 128
	// maxTagSize is what the four 7-bit bytes of the tag header can express.
	maxTagSize = 1<<28 - 1

	// footerFlag marks a v2.4 tag that repeats its header after the frames; the size field does not count it.
	footerFlag = 0x10

	encodingLatin1 = 0x00
	encodingUTF16  = 0x01

	pictureFrontCover = 0x03
	timestampMillis   = 0x02
	contentLyrics     = 0x01

	copyChunk = 32 << 10
)

// Write copies the MP3 from src to dst with t as its tag. A tag src already carries is replaced.
func Write(dst io.Writer, src io.Reader, t Tags) error {
	head, cover, err := build(t)
	if err != nil {
		return err
	}

	// The old tag is skipped before anything is written: a source that breaks in its tag leaves dst untouched.
	br := bufio.NewReaderSize(src, copyChunk)
	if err := skipID3v2(br); err != nil {
		return fmt.Errorf("tags: read: %w", err)
	}

	if len(head) > 0 {
		if _, err := dst.Write(head); err != nil {
			return fmt.Errorf("tags: write: %w", err)
		}
	}
	if len(cover) > 0 {
		if _, err := dst.Write(cover); err != nil {
			return fmt.Errorf("tags: write: %w", err)
		}
	}
	return copyAudio(dst, br)
}

// build returns the tag in two parts: head ends inside the APIC frame when there is a cover, and the picture bytes
// follow as they are. The cover is the one large field, so it is never copied.
func build(t Tags) (head, cover []byte, err error) {
	var frames bytes.Buffer

	text := func(id, s string) {
		if s = clean(s); s == "" {
			return
		}
		putFrame(&frames, id, 0, []byte{encodingUTF16}, utf16LE(s, false))
	}
	text("TIT2", t.Title)
	number := func(id string, n int64) {
		if n > 0 {
			text(id, strconv.FormatInt(n, 10))
		}
	}
	text("TPE1", t.Artist)
	text("TPE2", t.Artist) // the album's artist: without it players split an album into one per song
	text("TALB", t.Album)
	number("TRCK", int64(t.Track))
	text("TCON", t.Genre)
	if t.Year <= 9999 { // the frame is four digits
		number("TYER", int64(t.Year))
	}
	number("TBPM", int64(t.BPM))
	text("TKEY", t.Key)
	number("TLEN", t.Millis)

	lang := []byte(language(t.Language))
	if string(lang) != "und" {
		text("TLAN", string(lang))
	}
	if lyrics := clean(t.Lyrics); lyrics != "" {
		putFrame(&frames, "USLT", 0,
			[]byte{encodingUTF16}, lang,
			utf16LE("", true), // content descriptor: none
			utf16LE(lyrics, false))
	}

	if len(t.Synced) > 0 {
		// Players walk the fragments in file order and expect time to move forward. The sort is stable so
		// fragments sharing a timestamp keep the order of the words, and it works on a copy: the caller's
		// slice is not ours to reorder.
		synced := slices.Clone(t.Synced)
		slices.SortStableFunc(synced, func(a, b Synced) int {
			switch {
			case a.Millis < b.Millis:
				return -1
			case a.Millis > b.Millis:
				return 1
			}
			return 0
		})
		var body bytes.Buffer
		body.WriteByte(encodingUTF16)
		body.Write(lang)
		body.WriteByte(timestampMillis)
		body.WriteByte(contentLyrics)
		body.Write(utf16LE("", true)) // content descriptor: none
		var ms [4]byte
		for _, s := range synced {
			body.Write(utf16LE(clean(s.Text), true))
			binary.BigEndian.PutUint32(ms[:], s.Millis)
			body.Write(ms[:])
		}
		putFrame(&frames, "SYLT", 0, body.Bytes())
	}

	if len(t.Cover) > 0 {
		cover = t.Cover
		// Latin-1 with an empty description: nothing here needs UTF-16, and the plain form is the one every
		// player's picture parser handles.
		putFrame(&frames, "APIC", len(cover),
			[]byte{encodingLatin1},
			[]byte(coverMIME(t.CoverMIME, cover)), []byte{0},
			[]byte{pictureFrontCover},
			[]byte{0})
	}

	if frames.Len() == 0 {
		return nil, nil, nil
	}
	size := frames.Len() + len(cover)
	if size > maxTagSize {
		return nil, nil, fmt.Errorf("tags: tag of %d bytes exceeds the ID3v2 limit of %d", size, maxTagSize)
	}

	head = make([]byte, 0, headerSize+frames.Len())
	head = append(head, 'I', 'D', '3', 3, 0, 0)
	// Four 7-bit groups; size is at most maxTagSize, so nothing is lost.
	head = append(head, byte(size>>21&0x7f), byte(size>>14&0x7f), byte(size>>7&0x7f), byte(size&0x7f)) // #nosec G115 -- masked to 7 bits
	head = append(head, frames.Bytes()...)
	return head, cover, nil
}

// putFrame appends a v2.3 frame made of parts. extra is the length of body bytes that follow outside the buffer.
// The size is a plain 32-bit number in v2.3, unlike the tag header's.
func putFrame(b *bytes.Buffer, id string, extra int, parts ...[]byte) {
	size := extra
	for _, p := range parts {
		size += len(p)
	}
	var hdr [headerSize]byte
	copy(hdr[:4], id)
	// A size beyond 32 bits cannot be reached: the tag limit, checked by the caller, is far below it. Clamping
	// keeps the conversion honest until that check rejects the tag.
	binary.BigEndian.PutUint32(hdr[4:8], uint32(min(size, 1<<32-1))) // #nosec G115 -- clamped on the line
	b.Write(hdr[:])
	for _, p := range parts {
		b.Write(p)
	}
}

// utf16LE encodes s as UTF-16 little-endian with a byte order mark, optionally with the two-byte terminator.
func utf16LE(s string, terminate bool) []byte {
	units := utf16.Encode([]rune(s))
	b := make([]byte, 0, 2+2*len(units)+2)
	b = append(b, 0xff, 0xfe)
	for _, u := range units {
		b = append(b, byte(u&0xff), byte(u>>8)) // #nosec G115 -- the low and the high byte of a 16-bit unit
	}
	if terminate {
		b = append(b, 0, 0)
	}
	return b
}

// clean drops NUL characters: in a frame they end the string, and everything after would be read as the next field.
func clean(s string) string {
	return strings.ReplaceAll(s, "\x00", "")
}

// language returns s as a three-letter lower-case code, "und" (undetermined) for anything else.
func language(s string) string {
	if len(s) != 3 {
		return "und"
	}
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c < 'a' || c > 'z' {
			return "und"
		}
		b[i] = c
	}
	return string(b)
}

// coverMIME returns mime when it can stand in the frame as it is, else a type read from the picture's first bytes.
func coverMIME(mime string, cover []byte) string {
	ok := mime != ""
	for i := 0; i < len(mime); i++ {
		if mime[i] <= ' ' || mime[i] > '~' {
			ok = false
		}
	}
	if ok {
		return mime
	}
	if bytes.HasPrefix(cover, []byte("\x89PNG\r\n\x1a\n")) {
		return "image/png"
	}
	return "image/jpeg"
}

// skipID3v2 moves br past every ID3v2 tag at its start; taggers that prepend without looking leave several.
// A tag cut short by the end of the input takes the rest of the input with it.
func skipID3v2(br *bufio.Reader) error {
	for {
		hdr, err := br.Peek(headerSize)
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil // too short for a tag: all of it is audio
			}
			return err
		}
		n, ok := id3v2Length(hdr)
		if !ok {
			return nil
		}
		if _, err := br.Discard(n); err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}

// id3v2Length reports the full length of the tag whose header hdr is, footer included.
func id3v2Length(hdr []byte) (int, bool) {
	if len(hdr) < headerSize || hdr[0] != 'I' || hdr[1] != 'D' || hdr[2] != '3' {
		return 0, false
	}
	// The format rules these values out so that a tag header never looks like an MPEG frame sync, which also
	// tells a real header from audio that happens to start with "ID3".
	if hdr[3] == 0xff || hdr[4] == 0xff {
		return 0, false
	}
	size := 0
	for _, b := range hdr[6:10] {
		if b >= 0x80 {
			return 0, false
		}
		size = size<<7 | int(b)
	}
	n := headerSize + size
	if hdr[5]&footerFlag != 0 {
		n += headerSize
	}
	return n, true
}

// copyAudio copies src to dst without a trailing ID3v1 tag. Whether the last 128 bytes are such a tag is known only
// at the end of the input, so that many bytes are always held back.
func copyAudio(dst io.Writer, src io.Reader) error {
	buf := make([]byte, id3v1Size+copyChunk)
	held := 0
	for {
		n, err := src.Read(buf[held:])
		held += n
		if held > id3v1Size {
			out := held - id3v1Size
			if _, werr := dst.Write(buf[:out]); werr != nil {
				return fmt.Errorf("tags: write: %w", werr)
			}
			copy(buf, buf[out:held])
			held = id3v1Size
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("tags: read: %w", err)
		}
	}
	if held == id3v1Size && bytes.HasPrefix(buf[:held], []byte("TAG")) {
		return nil
	}
	if held > 0 {
		if _, err := dst.Write(buf[:held]); err != nil {
			return fmt.Errorf("tags: write: %w", err)
		}
	}
	return nil
}
