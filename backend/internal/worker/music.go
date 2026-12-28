package worker

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// music is the client of the music service's HTTP API (its docs/API.md).
type music struct {
	base string
	// api bounds a JSON call as a whole; files has no such bound, a song's download ends with its context.
	api, files *http.Client
}

func newMusic(base string) *music {
	return &music{
		base:  strings.TrimRight(base, "/"),
		api:   &http.Client{Timeout: 30 * time.Second},
		files: &http.Client{},
	}
}

// upstreamError is a call the service did not answer with success. status 0: it did not answer at all.
type upstreamError struct {
	status int
	msg    string
}

func (e *upstreamError) Error() string {
	if e.status == 0 {
		return "music service unreachable: " + e.msg
	}
	return fmt.Sprintf("music service: %d %s", e.status, e.msg)
}

// unavailable: down, still loading its model, or its model process gone. The app asks again later.
func (e *upstreamError) unavailable() bool {
	return e.status == 0 || e.status == http.StatusServiceUnavailable
}

// upstream reads a failed reply's {"error": …}; a reply that is no such JSON (a proxy's page) gives its status text.
func upstream(resp *http.Response) *upstreamError {
	var body struct {
		Error string `json:"error"`
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if json.Unmarshal(raw, &body) != nil || body.Error == "" {
		body.Error = http.StatusText(resp.StatusCode)
	}
	return &upstreamError{status: resp.StatusCode, msg: body.Error}
}

func (m *music) do(ctx context.Context, c *http.Client, method, path string, in any) (*http.Response, error) {
	var body io.Reader
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(raw)
	}
	// #nosec G704 -- the configured music service; the path holds nothing but a checked take id
	req, err := http.NewRequestWithContext(ctx, method, m.base+path, body)
	if err != nil {
		return nil, err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return m.send(c, req)
}

// send does the exchange; any reply but a success is an upstreamError.
func (m *music) send(c *http.Client, req *http.Request) (*http.Response, error) {
	resp, err := c.Do(req) // #nosec G704 -- the configured music service
	if err != nil {
		if err := req.Context().Err(); err != nil {
			return nil, err
		}
		return nil, &upstreamError{msg: "no answer"} // never err's text: it repeats the address
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		defer func() { _ = resp.Body.Close() }()
		return nil, upstream(resp)
	}
	return resp, nil
}

// call is one JSON exchange. A success whose body does not parse counts as a bad gateway, not as a worker fault.
func (m *music) call(ctx context.Context, method, path string, in, out any) error {
	resp, err := m.do(ctx, m.api, method, path, in)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	return read(ctx, resp.Body, out)
}

// read parses a success's body into out, nil for a reply nobody needs. The caller closes the body.
func read(ctx context.Context, body io.Reader, out any) error {
	if out == nil {
		return nil
	}
	if err := json.NewDecoder(io.LimitReader(body, 16<<20)).Decode(out); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return &upstreamError{status: http.StatusBadGateway, msg: "unreadable reply"}
	}
	return nil
}

// serviceInfo is the part of /api/info the worker reports. model is not in the service's docs but in its replies.
type serviceInfo struct {
	Readiness string `json:"readiness"`
	Busy      bool   `json:"busy"`
	Model     string `json:"model"`
}

func (m *music) info(ctx context.Context) (serviceInfo, error) {
	var out serviceInfo
	return out, m.call(ctx, http.MethodGet, "/api/info", nil, &out)
}

// startedModel is the model the service was started with, "" when it does not say.
func (m *music) startedModel(ctx context.Context) string {
	var out struct {
		Model string `json:"model"`
	}
	if m.call(ctx, http.MethodGet, "/api/service/config", nil, &out) != nil {
		return ""
	}
	return out.Model
}

// newSong is the body of POST /api/sessions. A zero value is left out: the music model then decides.
type newSong struct {
	Caption       string `json:"caption"`
	Lyrics        string `json:"lyrics,omitempty"`
	Duration      int    `json:"duration,omitempty"`
	BPM           int    `json:"bpm,omitempty"`
	Keyscale      string `json:"keyscale,omitempty"`
	Timesignature int    `json:"timesignature,omitempty"`
	Language      string `json:"language,omitempty"`
	Seed          int64  `json:"seed,omitempty"`
	Batch         int    `json:"batch,omitempty"`
	// Score is ABC notation to follow. Tempo, key and metre are then left out: the service takes them from the score,
	// but a value given beside it wins and contradicts what is sung.
	Score string `json:"score,omitempty"`
	// YuE2Plan is what YuE2 takes from a score; the other models ignore the field.
	YuE2Plan string `json:"yue2_cot,omitempty"`
}

// song is the service's song object.
type song struct {
	ID      string `json:"id"`
	Status  string `json:"status"`
	Options struct {
		Seed int64 `json:"seed"`
	} `json:"options"`
	Batch []string `json:"batch"`
}

func (m *music) create(ctx context.Context, in newSong) (song, error) {
	var out song
	return out, m.call(ctx, http.MethodPost, "/api/sessions", in, &out)
}

func (m *music) session(ctx context.Context, id string) (song, error) {
	var out song
	return out, m.call(ctx, http.MethodGet, "/api/sessions/"+id, nil, &out)
}

func (m *music) stop(ctx context.Context, id string) error {
	return m.call(ctx, http.MethodPost, "/api/sessions/"+id+"/stop", struct{}{}, nil)
}

// pageSize is the most events the service returns per call; a full page means there may be more.
const pageSize = 256

// event is one entry of a song's event log, with the fields of the kinds the worker reads.
type event struct {
	Seq      int64          `json:"seq"`
	Event    string         `json:"event"`
	Stage    string         `json:"stage"`
	Message  string         `json:"message"`
	End      float64        `json:"end"`
	Metadata map[string]any `json:"metadata"`
}

// progress is the service's snapshot of the stage that is counting right now.
type progress struct {
	Stage   string   `json:"stage"`
	Current float64  `json:"current"`
	Total   *float64 `json:"total"`
}

type eventPage struct {
	Events   []event   `json:"events"`
	Status   string    `json:"status"`
	Progress *progress `json:"progress"`
}

func (m *music) events(ctx context.Context, id string, since int64) (eventPage, error) {
	var out eventPage
	q := url.Values{"since": {strconv.FormatInt(since, 10)}, "progress": {"1"}}
	return out, m.call(ctx, http.MethodGet, "/api/sessions/"+id+"/events?"+q.Encode(), nil, &out)
}

// flacPath is the song as the service's lossless file.
func flacPath(id string) string { return "/api/sessions/" + id + "/flac" }

// file opens one of the service's audio files. The caller closes it.
func (m *music) file(ctx context.Context, path string) (io.ReadCloser, error) {
	resp, err := m.do(ctx, m.files, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	return resp.Body, nil
}

// transcribes says whether the service's transcriber (SheetSage2) is set up. The service starts it to find out.
func (m *music) transcribes(ctx context.Context) (bool, error) {
	var out struct {
		Ready bool `json:"ready"`
	}
	err := m.call(ctx, http.MethodGet, "/api/cover", nil, &out)
	return out.Ready, err
}

// upload adds the audio file at path to the service's library and returns the new song's id.
func (m *music) upload(ctx context.Context, path, contentType string) (string, error) {
	f, err := os.Open(path) // #nosec G304 -- a temp file made by the worker
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil {
		return "", err
	}
	// A plain reader, not the file itself: Go would send that with sendfile, which a macOS sandbox refuses.
	body := struct{ io.Reader }{f}
	// #nosec G704 -- the configured music service
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, m.base+"/api/library/upload", body)
	if err != nil {
		return "", err
	}
	req.ContentLength = st.Size()
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	req.Header.Set("X-Filename", "tune") // the song's title there when the file has no tags
	resp, err := m.send(m.files, req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	var out song
	if err := read(ctx, resp.Body, &out); err != nil {
		return "", err
	}
	if !takeID.MatchString(out.ID) {
		return "", &upstreamError{status: http.StatusBadGateway, msg: "unreadable reply"}
	}
	return out.ID, nil
}

// score has the service transcribe a song of its library. It answers when it is done, after minutes: only ctx bounds
// the call.
func (m *music) score(ctx context.Context, id string) (string, error) {
	resp, err := m.do(ctx, m.files, http.MethodPost, "/api/sessions/"+id+"/score", struct{}{})
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	var out struct {
		ABC string `json:"abc"`
	}
	err = read(ctx, resp.Body, &out)
	return out.ABC, err
}

// remove deletes a song from the service's library.
func (m *music) remove(ctx context.Context, id string) error {
	in := struct {
		Action string `json:"action"`
		ID     string `json:"id"`
	}{"delete_song", id}
	return m.call(ctx, http.MethodPost, "/api/library", in, nil)
}

// retake starts a new song that keeps the first seconds of id. The service takes no retake without a seed.
func (m *music) retake(ctx context.Context, id string, seconds float64, seed int64) (song, error) {
	in := struct {
		Seconds float64 `json:"seconds"`
		Seed    int64   `json:"seed"`
	}{seconds, seed}
	var out song
	return out, m.call(ctx, http.MethodPost, "/api/sessions/"+id+"/retake", in, &out)
}
