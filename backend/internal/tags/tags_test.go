package tags

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
	"unicode/utf16"
)

// frame is one parsed ID3v2.3 frame.
type frame struct {
	id   string
	body []byte
}

// parse reads back what Write produced: the frames of the leading tag and the bytes after it. It is strict about
// everything Write promises (version, no flags, no padding), so a layout slip fails here and not in a player.
func parse(t *testing.T, out []byte) ([]frame, []byte) {
	t.Helper()
	if len(out) < 10 || string(out[:3]) != "ID3" {
		t.Fatalf("output does not start with an ID3v2 header: % x", out[:min(len(out), 10)])
	}
	if out[3] != 3 || out[4] != 0 {
		t.Fatalf("version = 2.%d.%d, want 2.3.0", out[3], out[4])
	}
	if out[5] != 0 {
		t.Fatalf("tag flags = %#x, want 0", out[5])
	}
	size := 0
	for _, b := range out[6:10] {
		if b >= 0x80 {
			t.Fatalf("tag size is not synchsafe: % x", out[6:10])
		}
		size = size<<7 | int(b)
	}
	if len(out) < 10+size {
		t.Fatalf("tag size %d exceeds the output (%d bytes)", size, len(out))
	}
	rest := out[10 : 10+size]
	var frames []frame
	for len(rest) > 0 {
		if len(rest) < 10 {
			t.Fatalf("%d stray bytes at the end of the tag", len(rest))
		}
		id := string(rest[:4])
		n := int(binary.BigEndian.Uint32(rest[4:8]))
		if rest[8] != 0 || rest[9] != 0 {
			t.Fatalf("%s: frame flags = % x, want none", id, rest[8:10])
		}
		if len(rest) < 10+n {
			t.Fatalf("%s: size %d runs past the tag", id, n)
		}
		frames = append(frames, frame{id: id, body: rest[10 : 10+n]})
		rest = rest[10+n:]
	}
	return frames, out[10+size:]
}

// decode16 turns UTF-16 with a little-endian byte order mark back into a string.
func decode16(t *testing.T, b []byte) string {
	t.Helper()
	if len(b) < 2 || b[0] != 0xff || b[1] != 0xfe {
		t.Fatalf("text has no little-endian byte order mark: % x", b[:min(len(b), 4)])
	}
	b = b[2:]
	if len(b)%2 != 0 {
		t.Fatalf("odd UTF-16 length %d", len(b))
	}
	units := make([]uint16, len(b)/2)
	for i := range units {
		units[i] = binary.LittleEndian.Uint16(b[2*i:])
	}
	return string(utf16.Decode(units))
}

// cut16 splits b at the first two-byte terminator on an even offset.
func cut16(t *testing.T, b []byte) (text string, rest []byte) {
	t.Helper()
	for i := 0; i+1 < len(b); i += 2 {
		if b[i] == 0 && b[i+1] == 0 {
			return decode16(t, b[:i]), b[i+2:]
		}
	}
	t.Fatalf("no UTF-16 terminator in % x", b)
	return "", nil
}

func find(t *testing.T, frames []frame, id string) []byte {
	t.Helper()
	var body []byte
	n := 0
	for _, f := range frames {
		if f.id == id {
			body = f.body
			n++
		}
	}
	if n != 1 {
		t.Fatalf("%d %s frames, want 1", n, id)
	}
	return body
}

func ids(frames []frame) []string {
	out := make([]string, len(frames))
	for i, f := range frames {
		out[i] = f.id
	}
	return out
}

// textOf decodes a text information frame.
func textOf(t *testing.T, frames []frame, id string) string {
	t.Helper()
	body := find(t, frames, id)
	if len(body) == 0 || body[0] != 0x01 {
		t.Fatalf("%s: encoding byte missing or not UTF-16: % x", id, body)
	}
	return decode16(t, body[1:])
}

// audio returns n bytes that look like nothing in particular behind an MPEG frame sync.
func audio(n int) []byte {
	b := make([]byte, n)
	x := uint32(2463534242)
	for i := range b {
		x ^= x << 13
		x ^= x >> 17
		x ^= x << 5
		b[i] = byte(x)
	}
	if n >= 2 {
		b[0], b[1] = 0xff, 0xfb
	}
	return b
}

// oldV2 builds an existing ID3v2.4 tag with a body of size bytes.
func oldV2(size int, footer bool) []byte {
	flags := byte(0)
	if footer {
		flags = 0x10
	}
	b := []byte{'I', 'D', '3', 4, 0, flags,
		byte(size>>21) & 0x7f, byte(size>>14) & 0x7f, byte(size>>7) & 0x7f, byte(size) & 0x7f}
	b = append(b, bytes.Repeat([]byte{0xaa}, size)...)
	if footer {
		b = append(b, '3', 'D', 'I', 4, 0, flags,
			byte(size>>21)&0x7f, byte(size>>14)&0x7f, byte(size>>7)&0x7f, byte(size)&0x7f)
	}
	return b
}

func oldV1() []byte {
	b := make([]byte, 128)
	copy(b, "TAGAn old title")
	return b
}

func write(t *testing.T, src []byte, tg Tags) []byte {
	t.Helper()
	var out bytes.Buffer
	if err := Write(&out, bytes.NewReader(src), tg); err != nil {
		t.Fatalf("Write: %v", err)
	}
	return out.Bytes()
}

func TestWrite_textFrames(t *testing.T) {
	in := audio(1000)
	frames, rest := parse(t, write(t, in, Tags{
		Title:  "Zürich bei Nacht",
		Artist: "Die Ärzte & Söhne",
		Album:  "東京の夜",
		Track:  7,
		Genre:  "Indie Pop",
		Year:   2026, BPM: 96, Key: "F#m", Millis: 181500, Language: "deu",
	}))

	if got, want := ids(frames), []string{"TIT2", "TPE1", "TPE2", "TALB", "TRCK", "TCON", "TYER", "TBPM", "TKEY",
		"TLEN", "TLAN"}; !slices.Equal(got, want) {
		t.Fatalf("frames = %v, want %v", got, want)
	}
	for id, want := range map[string]string{
		"TIT2": "Zürich bei Nacht",
		"TPE1": "Die Ärzte & Söhne",
		"TALB": "東京の夜",
		"TRCK": "7",
		"TCON": "Indie Pop",
		"TPE2": "Die Ärzte & Söhne",
		"TYER": "2026",
		"TBPM": "96",
		"TKEY": "F#m",
		"TLEN": "181500",
		"TLAN": "deu",
	} {
		if got := textOf(t, frames, id); got != want {
			t.Errorf("%s = %q, want %q", id, got, want)
		}
	}
	if !bytes.Equal(rest, in) {
		t.Error("audio differs from the input")
	}
}

func TestWrite_textFrameBytes(t *testing.T) {
	// One frame spelled out byte by byte: the reader above shares no code with Write, but it could share a
	// misreading of the format.
	out := write(t, nil, Tags{Title: "Aü"})
	want := []byte{
		'I', 'D', '3', 3, 0, 0, 0, 0, 0, 17,
		'T', 'I', 'T', '2', 0, 0, 0, 7, 0, 0,
		0x01, 0xff, 0xfe, 'A', 0, 0xfc, 0,
	}
	if !bytes.Equal(out, want) {
		t.Fatalf("output = % x\nwant     % x", out, want)
	}
}

func TestWrite_onlySetFields(t *testing.T) {
	frames, _ := parse(t, write(t, audio(10), Tags{Artist: "Solo", Track: -1, Year: 12026, Language: "de", CoverMIME: "image/png"}))
	if got := ids(frames); !slices.Equal(got, []string{"TPE1", "TPE2"}) {
		t.Fatalf("frames = %v, want only the artist's", got)
	}
}

func TestWrite_lyrics(t *testing.T) {
	lyrics := "Über den Dächern\nfällt leiser Regen\n\nGrüsse aus Zürich"
	frames, _ := parse(t, write(t, audio(10), Tags{Lyrics: lyrics, Language: "DEU"}))

	body := find(t, frames, "USLT")
	if body[0] != 0x01 {
		t.Fatalf("encoding = %#x, want UTF-16", body[0])
	}
	if got := string(body[1:4]); got != "deu" {
		t.Errorf("language = %q, want deu", got)
	}
	desc, text := cut16(t, body[4:])
	if desc != "" {
		t.Errorf("descriptor = %q, want empty", desc)
	}
	if got := decode16(t, text); got != lyrics {
		t.Errorf("lyrics = %q, want %q", got, lyrics)
	}
}

func TestWrite_language(t *testing.T) {
	for in, want := range map[string]string{
		"":     "und",
		"eng":  "eng",
		"Deu":  "deu",
		"FRA":  "fra",
		"de":   "und",
		"deut": "und",
		"d3u":  "und",
		"dé":   "und", // three bytes, two letters
		"   ":  "und",
	} {
		frames, _ := parse(t, write(t, nil, Tags{Lyrics: "la", Language: in, Synced: []Synced{{Text: "la"}}}))
		if got := string(find(t, frames, "USLT")[1:4]); got != want {
			t.Errorf("USLT language for %q = %q, want %q", in, got, want)
		}
		if got := string(find(t, frames, "SYLT")[1:4]); got != want {
			t.Errorf("SYLT language for %q = %q, want %q", in, got, want)
		}
	}
}

func TestWrite_cover(t *testing.T) {
	jpeg := append([]byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x00}, audio(70_000)...)
	png := append([]byte("\x89PNG\r\n\x1a\n"), audio(500)...)

	for _, tc := range []struct {
		name     string
		cover    []byte
		mime     string
		wantMIME string
	}{
		{"jpeg", jpeg, "image/jpeg", "image/jpeg"},
		{"png", png, "image/png", "image/png"},
		{"given type wins", png, "image/webp", "image/webp"},
		{"no type, png", png, "", "image/png"},
		{"no type, jpeg", jpeg, "", "image/jpeg"},
		{"unusable type", png, "image/p\x00ng", "image/png"},
		{"type with a space", jpeg, "image jpeg", "image/jpeg"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := audio(300)
			frames, rest := parse(t, write(t, in, Tags{Title: "With cover", Cover: tc.cover, CoverMIME: tc.mime}))
			body := find(t, frames, "APIC")
			if body[0] != 0x00 {
				t.Fatalf("encoding = %#x, want Latin-1", body[0])
			}
			mime, after, ok := bytes.Cut(body[1:], []byte{0})
			if !ok {
				t.Fatal("MIME type is not terminated")
			}
			if string(mime) != tc.wantMIME {
				t.Errorf("MIME = %q, want %q", mime, tc.wantMIME)
			}
			if after[0] != 0x03 {
				t.Errorf("picture type = %#x, want 3 (front cover)", after[0])
			}
			if after[1] != 0x00 {
				t.Errorf("description is not empty: %#x", after[1])
			}
			if !bytes.Equal(after[2:], tc.cover) {
				t.Error("cover bytes differ")
			}
			if !bytes.Equal(rest, in) {
				t.Error("audio differs from the input")
			}
		})
	}
}

// syncedOf decodes a SYLT frame into its fragments.
func syncedOf(t *testing.T, body []byte) []Synced {
	t.Helper()
	if body[0] != 0x01 {
		t.Fatalf("encoding = %#x, want UTF-16", body[0])
	}
	if body[4] != 0x02 {
		t.Fatalf("timestamp format = %#x, want 2 (milliseconds)", body[4])
	}
	if body[5] != 0x01 {
		t.Fatalf("content type = %#x, want 1 (lyrics)", body[5])
	}
	desc, rest := cut16(t, body[6:])
	if desc != "" {
		t.Fatalf("descriptor = %q, want empty", desc)
	}
	var out []Synced
	for len(rest) > 0 {
		var text string
		text, rest = cut16(t, rest)
		if len(rest) < 4 {
			t.Fatalf("fragment %q has no timestamp", text)
		}
		out = append(out, Synced{Text: text, Millis: binary.BigEndian.Uint32(rest)})
		rest = rest[4:]
	}
	return out
}

func TestWrite_synced(t *testing.T) {
	in := []Synced{
		{Text: "Grüsse", Millis: 500},
		{Text: " aus", Millis: 900},
		{Text: "\nZürich", Millis: 2000},
		{Text: " 東京", Millis: 4_000_000_000},
	}
	frames, _ := parse(t, write(t, audio(10), Tags{Synced: in, Language: "deu"}))
	body := find(t, frames, "SYLT")
	if got := string(body[1:4]); got != "deu" {
		t.Errorf("language = %q, want deu", got)
	}
	if got := syncedOf(t, body); !slices.Equal(got, in) {
		t.Errorf("fragments = %+v, want %+v", got, in)
	}
}

func TestWrite_syncedOutOfOrder(t *testing.T) {
	in := []Synced{
		{Text: "\nthird", Millis: 3000},
		{Text: "first", Millis: 1000},
		{Text: " second", Millis: 2000},
		{Text: " second-b", Millis: 2000},
		{Text: " second-c", Millis: 2000},
		{Text: "zero", Millis: 0},
	}
	given := slices.Clone(in)
	frames, _ := parse(t, write(t, nil, Tags{Synced: in}))

	want := []Synced{
		{Text: "zero", Millis: 0},
		{Text: "first", Millis: 1000},
		{Text: " second", Millis: 2000},
		{Text: " second-b", Millis: 2000},
		{Text: " second-c", Millis: 2000},
		{Text: "\nthird", Millis: 3000},
	}
	if got := syncedOf(t, find(t, frames, "SYLT")); !slices.Equal(got, want) {
		t.Errorf("fragments = %+v, want %+v", got, want)
	}
	if !slices.Equal(in, given) {
		t.Error("Write reordered the caller's slice")
	}
}

func TestWrite_dropsNUL(t *testing.T) {
	frames, _ := parse(t, write(t, nil, Tags{
		Title:  "A\x00B",
		Artist: "\x00",
		Lyrics: "one\x00two",
		Synced: []Synced{{Text: "x\x00y", Millis: 5}, {Text: "z", Millis: 6}},
	}))
	if got, want := ids(frames), []string{"TIT2", "USLT", "SYLT"}; !slices.Equal(got, want) {
		t.Fatalf("frames = %v, want %v", got, want)
	}
	if got := textOf(t, frames, "TIT2"); got != "AB" {
		t.Errorf("title = %q, want AB", got)
	}
	_, text := cut16(t, find(t, frames, "USLT")[4:])
	if got := decode16(t, text); got != "onetwo" {
		t.Errorf("lyrics = %q, want onetwo", got)
	}
	want := []Synced{{Text: "xy", Millis: 5}, {Text: "z", Millis: 6}}
	if got := syncedOf(t, find(t, frames, "SYLT")); !slices.Equal(got, want) {
		t.Errorf("fragments = %+v, want %+v", got, want)
	}
}

func TestWrite_allFrames(t *testing.T) {
	in := audio(5000)
	cover := audio(999)
	frames, rest := parse(t, write(t, in, Tags{
		Title: "T", Artist: "A", Album: "L", Track: 12, Genre: "G",
		Lyrics: "la\nla", Language: "eng",
		Cover: cover, CoverMIME: "image/jpeg",
		Synced: []Synced{{Text: "la", Millis: 1}, {Text: "\nla", Millis: 2}},
	}))
	want := []string{"TIT2", "TPE1", "TPE2", "TALB", "TRCK", "TCON", "TLAN", "USLT", "SYLT", "APIC"}
	if got := ids(frames); !slices.Equal(got, want) {
		t.Fatalf("frames = %v, want %v", got, want)
	}
	if got := textOf(t, frames, "TRCK"); got != "12" {
		t.Errorf("track = %q, want 12", got)
	}
	if !bytes.HasSuffix(find(t, frames, "APIC"), cover) {
		t.Error("cover bytes differ")
	}
	if !bytes.Equal(rest, in) {
		t.Error("audio differs from the input")
	}
}

// sources lists inputs whose audio part is known.
func sources() []struct {
	name  string
	src   []byte
	audio []byte
} {
	big := audio(200_000) // several read chunks
	small := audio(100)   // shorter than an ID3v1 tag
	exact := audio(128)   // exactly the length held back
	join := func(parts ...[]byte) []byte { return bytes.Join(parts, nil) }
	looksTagged := append([]byte("ID3\x04\x00\x00\x00\x00\x80\x00"), audio(50)...) // size byte not synchsafe
	syncVersion := append([]byte("ID3\xff\x00\x00\x00\x00\x00\x05"), audio(50)...)
	tagInside := join(audio(300), oldV1(), audio(300))

	return []struct {
		name  string
		src   []byte
		audio []byte
	}{
		{"no tag", big, big},
		{"id3v2", join(oldV2(3000, false), big), big},
		{"id3v2 larger than the read buffer", join(oldV2(100_000, false), big), big},
		{"two stacked id3v2", join(oldV2(700, false), oldV2(40, false), big), big},
		{"id3v2 with footer", join(oldV2(900, true), big), big},
		{"empty id3v2", join(oldV2(0, false), big), big},
		{"id3v1", join(big, oldV1()), big},
		{"id3v2 and id3v1", join(oldV2(512, false), big, oldV1()), big},
		{"stacked, footer and id3v1", join(oldV2(64, true), oldV2(64, false), big, oldV1()), big},
		{"short audio", small, small},
		{"short audio behind id3v2", join(oldV2(20, false), small), small},
		{"short audio before id3v1", join(small, oldV1()), small},
		{"128 bytes of audio", exact, exact},
		{"129 bytes of audio", audio(129), audio(129)},
		{"one byte", []byte{0xff}, []byte{0xff}},
		{"empty", nil, nil},
		{"only id3v2", oldV2(300, false), nil},
		{"only id3v1", oldV1(), nil},
		{"id3v2 cut short", oldV2(300, false)[:200], nil},
		{"id3v2 header cut short", []byte("ID3\x04\x00"), []byte("ID3\x04\x00")},
		{"ID3 without a synchsafe size", looksTagged, looksTagged},
		{"ID3 with a sync byte as version", syncVersion, syncVersion},
		{"TAG in the middle", tagInside, tagInside},
	}
}

func TestWrite_audioUntouched(t *testing.T) {
	tg := Tags{Title: "Same audio", Cover: audio(4000), CoverMIME: "image/png"}
	readers := map[string]func([]byte) io.Reader{
		"whole":            func(b []byte) io.Reader { return bytes.NewReader(b) },
		"byte by byte":     func(b []byte) io.Reader { return iotest.OneByteReader(bytes.NewReader(b)) },
		"data with EOF":    func(b []byte) io.Reader { return iotest.DataErrReader(bytes.NewReader(b)) },
		"half-full buffer": func(b []byte) io.Reader { return iotest.HalfReader(bytes.NewReader(b)) },
	}
	for _, tc := range sources() {
		for how, reader := range readers {
			t.Run(tc.name+"/"+how, func(t *testing.T) {
				var out bytes.Buffer
				if err := Write(&out, reader(tc.src), tg); err != nil {
					t.Fatalf("Write: %v", err)
				}
				frames, rest := parse(t, out.Bytes())
				if got := ids(frames); !slices.Equal(got, []string{"TIT2", "APIC"}) {
					t.Fatalf("frames = %v", got)
				}
				if !bytes.Equal(rest, tc.audio) {
					t.Errorf("audio: %d bytes, want %d; content differs", len(rest), len(tc.audio))
				}
			})
		}
	}
}

func TestWrite_emptyTagsGiveBareAudio(t *testing.T) {
	for _, tc := range sources() {
		t.Run(tc.name, func(t *testing.T) {
			if got := write(t, tc.src, Tags{}); !bytes.Equal(got, tc.audio) {
				t.Errorf("output: %d bytes, want the %d bytes of audio and nothing else", len(got), len(tc.audio))
			}
		})
	}
}

func TestWrite_tooLarge(t *testing.T) {
	// Never touched, so the pages are never backed by memory.
	cover := make([]byte, 1<<28)
	var out bytes.Buffer
	err := Write(&out, bytes.NewReader(audio(10)), Tags{Cover: cover, CoverMIME: "image/png"})
	if err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("err = %v, want the size limit", err)
	}
	if out.Len() != 0 {
		t.Errorf("%d bytes written before the refusal", out.Len())
	}
}

func TestBuild_largestTag(t *testing.T) {
	// APIC around "image/png" costs 10 bytes of frame header and 13 of fields.
	cover := make([]byte, 1<<28-1-23)
	head, _, err := build(Tags{Cover: cover, CoverMIME: "image/png"})
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if got := head[6:10]; !bytes.Equal(got, []byte{0x7f, 0x7f, 0x7f, 0x7f}) {
		t.Errorf("size bytes = % x, want 7f 7f 7f 7f", got)
	}
	if _, _, err := build(Tags{Cover: append(cover[:len(cover):len(cover)], 0), CoverMIME: "image/png"}); err == nil {
		t.Error("one byte more was accepted")
	}
}

var errBoom = errors.New("boom")

// failAfter reads from r and fails once it is used up.
func failAfter(b []byte) io.Reader {
	return io.MultiReader(bytes.NewReader(b), iotest.ErrReader(errBoom))
}

func TestWrite_readError(t *testing.T) {
	for _, tc := range []struct {
		name      string
		src       []byte
		wantEmpty bool
	}{
		{"at once", nil, true},
		{"inside the old header", []byte("ID3\x04\x00"), true},
		{"inside the old tag", oldV2(5000, false)[:1000], true},
		{"inside the audio", audio(100_000), false},
		{"inside the last bytes", audio(50), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			err := Write(&out, failAfter(tc.src), Tags{Title: "x"})
			if !errors.Is(err, errBoom) {
				t.Fatalf("err = %v, want it to wrap the reader's error", err)
			}
			if tc.wantEmpty && out.Len() != 0 {
				t.Errorf("%d bytes written although the source broke in its tag", out.Len())
			}
		})
	}
}

// brokenWriter accepts a number of writes, then fails.
type brokenWriter struct{ ok int }

func (w *brokenWriter) Write(p []byte) (int, error) {
	if w.ok == 0 {
		return 0, errBoom
	}
	w.ok--
	return len(p), nil
}

func TestWrite_writeError(t *testing.T) {
	tg := Tags{Title: "x", Cover: audio(100), CoverMIME: "image/png"}
	for _, tc := range []struct {
		name string
		ok   int
		src  []byte
	}{
		{"tag", 0, audio(1000)},
		{"cover", 1, audio(1000)},
		{"audio", 2, audio(100_000)},
		{"last bytes", 2, audio(100)},
		{"last bytes after a full chunk", 3, audio(1000)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := Write(&brokenWriter{ok: tc.ok}, bytes.NewReader(tc.src), tg)
			if !errors.Is(err, errBoom) {
				t.Fatalf("err = %v, want it to wrap the writer's error", err)
			}
		})
	}
	// The cases above only mean something if a writer that lasts long enough gets through.
	if err := Write(&brokenWriter{ok: 4}, bytes.NewReader(audio(1000)), tg); err != nil {
		t.Fatalf("Write with enough writes: %v", err)
	}
}

func TestID3v2Length(t *testing.T) {
	for _, tc := range []struct {
		name   string
		hdr    string
		want   int
		wantOK bool
	}{
		{"v2.3", "ID3\x03\x00\x00\x00\x00\x02\x01", 10 + 257, true},
		{"v2.4 with footer", "ID3\x04\x00\x10\x00\x00\x00\x05", 25, true},
		{"largest", "ID3\x04\x00\x00\x7f\x7f\x7f\x7f", 10 + 1<<28 - 1, true},
		{"too short", "ID3\x04\x00\x00\x00\x00\x00", 0, false},
		{"not a tag", "\xff\xfb\x90\x00\x00\x00\x00\x00\x00\x00", 0, false},
		{"revision is a sync byte", "ID3\x04\xff\x00\x00\x00\x00\x05", 0, false},
		{"size not synchsafe", "ID3\x04\x00\x00\x00\x00\x00\x80", 0, false},
	} {
		got, ok := id3v2Length([]byte(tc.hdr))
		if got != tc.want || ok != tc.wantOK {
			t.Errorf("%s: id3v2Length = %d, %v; want %d, %v", tc.name, got, ok, tc.want, tc.wantOK)
		}
	}
}

func FuzzSkip(f *testing.F) {
	for _, tc := range sources() {
		f.Add(tc.src)
	}
	f.Add([]byte("ID3\x04\x00\x10\x7f\x7f\x7f\x7f"))
	f.Add([]byte("ID3ID3ID3ID3ID3ID3"))
	f.Add(append(oldV2(1, true), oldV2(2, true)...))

	f.Fuzz(func(t *testing.T, in []byte) {
		br := bufio.NewReaderSize(bytes.NewReader(in), 16)
		if err := skipID3v2(br); err != nil {
			t.Fatalf("skipID3v2: %v", err)
		}
		rest, _ := io.ReadAll(br)
		if !bytes.HasSuffix(in, rest) {
			t.Fatal("what is left is not the end of the input")
		}

		// Through Write with no tags, the output is a piece of the input: all that is left after the tags at
		// the start, or that without a final ID3v1 tag.
		var out bytes.Buffer
		if err := Write(&out, bytes.NewReader(in), Tags{}); err != nil {
			t.Fatalf("Write: %v", err)
		}
		switch {
		case bytes.Equal(out.Bytes(), rest):
		case len(rest) >= 128 && bytes.HasPrefix(rest[len(rest)-128:], []byte("TAG")) &&
			bytes.Equal(out.Bytes(), rest[:len(rest)-128]):
		default:
			t.Fatalf("output of %d bytes is neither the %d bytes of audio nor those without an ID3v1 tag",
				out.Len(), len(rest))
		}
	})
}

// TestWrite_ffprobe checks the tag against a reader we did not write.
func TestWrite_ffprobe(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not on PATH")
	}
	ffprobe, err := exec.LookPath("ffprobe")
	if err != nil {
		t.Skip("ffprobe not on PATH")
	}

	dir := t.TempDir()
	plain := filepath.Join(dir, "plain.mp3")
	// ffmpeg writes its own ID3v2 tag (title and encoder), so this is also a real tag to replace.
	gen := exec.CommandContext(t.Context(), ffmpeg, "-v", "error", "-f", "lavfi",
		"-i", "sine=frequency=440:duration=0.3", "-metadata", "title=Old title", "-metadata", "comment=old", plain)
	if out, err := gen.CombinedOutput(); err != nil {
		t.Skipf("ffmpeg cannot make an MP3 here: %v: %s", err, out)
	}
	src, err := os.ReadFile(plain)
	if err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	if err := Write(&out, bytes.NewReader(src), Tags{
		Title:    "Grüsse aus Zürich",
		Artist:   "東京の夜",
		Album:    "Probe",
		Track:    3,
		Genre:    "Indie Pop",
		Lyrics:   "eins\nzwei",
		Language: "deu",
		Synced:   []Synced{{Text: "eins", Millis: 0}, {Text: "\nzwei", Millis: 150}},
	}); err != nil {
		t.Fatalf("Write: %v", err)
	}
	tagged := filepath.Join(dir, "tagged.mp3")
	if err := os.WriteFile(tagged, out.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	probe := exec.CommandContext(t.Context(), ffprobe, "-v", "error",
		"-show_entries", "format=format_name:format_tags:stream=codec_name", "-of", "json", tagged)
	var stderr bytes.Buffer
	probe.Stderr = &stderr
	raw, err := probe.Output()
	if err != nil {
		t.Fatalf("ffprobe: %v: %s", err, stderr.String())
	}
	if stderr.Len() > 0 {
		t.Errorf("ffprobe complains: %s", stderr.String())
	}
	var got struct {
		Streams []struct {
			Codec string `json:"codec_name"`
		} `json:"streams"`
		Format struct {
			Name string            `json:"format_name"`
			Tags map[string]string `json:"tags"`
		} `json:"format"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("ffprobe output: %v: %s", err, raw)
	}
	if got.Format.Name != "mp3" || len(got.Streams) != 1 || got.Streams[0].Codec != "mp3" {
		t.Errorf("ffprobe no longer sees one MP3 stream: %s", raw)
	}
	for key, want := range map[string]string{
		"title":  "Grüsse aus Zürich",
		"artist": "東京の夜",
		"album":  "Probe",
		"track":  "3",
		"genre":  "Indie Pop",
		// ffprobe names the unsynchronised lyrics after their language.
		"lyrics-deu": "eins\nzwei",
	} {
		if got.Format.Tags[key] != want {
			t.Errorf("ffprobe %s = %q, want %q", key, got.Format.Tags[key], want)
		}
	}
	if _, ok := got.Format.Tags["comment"]; ok {
		t.Errorf("the old tag's comment survived: %v", got.Format.Tags)
	}
	t.Logf("ffprobe tags: %v", got.Format.Tags)
}
