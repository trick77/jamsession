// Package render records songs: a queue that hands each recording to the worker on the Mac, follows its takes and
// fetches their audio. Nothing is rendered here.
package render

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/trick77/jamsession/backend/internal/workerapi"
)

// maxJSON bounds a JSON answer of the worker; a take with its plan is a few hundred bytes.
const maxJSON = 1 << 20

// StatusError is an answer of the worker with a status of 400 and above.
type StatusError struct {
	Code int
	// Message is the worker's reason, empty when it sent none.
	Message string
}

func (e *StatusError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("worker: status %d", e.Code)
	}
	return fmt.Sprintf("worker: status %d: %s", e.Code, e.Message)
}

// refused reports whether err is the worker saying no for good: a request it will never accept, a take it does
// not know. Everything else (503, any other server error, no answer at all) may pass: the Mac sleeps, the music
// service restarts. How long that is waited for is away's question.
func refused(err error) bool {
	var se *StatusError
	if !errors.As(err, &se) {
		return false
	}
	return se.Code >= 400 && se.Code < 500 && se.Code != http.StatusRequestTimeout && se.Code != http.StatusTooManyRequests
}

// away reports whether err is the worker not answering at all, or its 503: the Mac sleeps, the music service is
// starting or busy. Only that is worth waiting for without end; any other answer may never get better.
func away(err error) bool {
	var le *localError
	if errors.As(err, &le) {
		return false
	}
	var se *StatusError
	if !errors.As(err, &se) {
		return true
	}
	return se.Code == http.StatusServiceUnavailable
}

// answerError is an answer that came whole, with a good status, and is not what was asked for: asking again
// brings the same.
type answerError struct{ err error }

func (e *answerError) Error() string { return e.err.Error() }
func (e *answerError) Unwrap() error { return e.err }

// undecodable reports whether err is an answer the worker gave and nobody can read.
func undecodable(err error) bool {
	var ae *answerError
	return errors.As(err, &ae)
}

// Client calls the worker over HTTP.
type Client struct {
	base string
	http *http.Client
}

// NewClient returns a client for the worker at baseURL ("http://mac.lan:8090"). hc nil means a client of its own.
// The client must carry no Timeout: it would cap the audio download. Every call is bounded by its context instead.
func NewClient(baseURL string, hc *http.Client) (*Client, error) {
	u, err := url.Parse(baseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("worker url %q: want http://host:port", baseURL)
	}
	if hc == nil {
		hc = &http.Client{}
	}
	return &Client{base: strings.TrimRight(baseURL, "/"), http: hc}, nil
}

// do sends the request and returns the response of a status below 400; the caller closes its body.
func (c *Client) do(ctx context.Context, method, path string, body any) (*http.Response, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, rd)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return c.send(req)
}

// send is do for a request built by the caller.
func (c *Client) send(req *http.Request) (*http.Response, error) {
	res, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode >= 400 {
		defer func() { _ = res.Body.Close() }()
		var e workerapi.Error
		// A body that is no Error (a proxy's page) leaves the message empty; the status says enough.
		_ = json.NewDecoder(io.LimitReader(res.Body, maxJSON)).Decode(&e)
		return nil, &StatusError{Code: res.StatusCode, Message: e.Error}
	}
	return res, nil
}

func (c *Client) json(ctx context.Context, method, path string, body, dst any) error {
	res, err := c.do(ctx, method, path, body)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	return decodeAnswer(res, dst)
}

// decodeAnswer reads the JSON of a good answer into dst.
func decodeAnswer(res *http.Response, dst any) error {
	if err := json.NewDecoder(io.LimitReader(res.Body, maxJSON)).Decode(dst); err != nil {
		werr := fmt.Errorf("worker: %s %s: %w", res.Request.Method, res.Request.URL.Path, err)
		var syntax *json.SyntaxError
		var typ *json.UnmarshalTypeError
		// An empty body is an answer too. A body that broke off is not: the connection went, which may pass.
		if errors.As(err, &syntax) || errors.As(err, &typ) || errors.Is(err, io.EOF) {
			return &answerError{werr}
		}
		return werr
	}
	return nil
}

// Info asks who answers and whether it can record.
func (c *Client) Info(ctx context.Context) (workerapi.Info, error) {
	var info workerapi.Info
	err := c.json(ctx, http.MethodGet, workerapi.PathInfo, nil, &info)
	return info, err
}

// Record starts the takes of one request and returns them in order.
func (c *Client) Record(ctx context.Context, req workerapi.RecordRequest) ([]workerapi.Take, error) {
	var res workerapi.RecordResponse
	err := c.json(ctx, http.MethodPost, workerapi.PathTakes, req, &res)
	return res.Takes, err
}

// Retake starts takes that keep the beginning of the take of that id, and returns them in order.
func (c *Client) Retake(ctx context.Context, id string, req workerapi.RetakeRequest) ([]workerapi.Take, error) {
	var res workerapi.RecordResponse
	err := c.json(ctx, http.MethodPost, workerapi.RetakePath(url.PathEscape(id)), req, &res)
	return res.Takes, err
}

// Lines listens for where the lines of a text are sung in a take. The answer takes as long as the listening.
func (c *Client) Lines(ctx context.Context, id string, req workerapi.AlignRequest) (workerapi.Alignment, error) {
	var al workerapi.Alignment
	err := c.json(ctx, http.MethodPost, workerapi.LinesPath(url.PathEscape(id)), req, &al)
	return al, err
}

// Tune has the melody of a recording written down: size bytes of audio of that mime. The answer takes as long as the
// listening.
func (c *Client) Tune(ctx context.Context, audio io.Reader, size int64, mime string) (workerapi.Tune, error) {
	// NopCloser: the transport closes a body that can be closed, and the file is the caller's.
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+workerapi.PathTunes, io.NopCloser(audio))
	if err != nil {
		return workerapi.Tune{}, err
	}
	req.ContentLength = size
	req.Header.Set("Content-Type", mime)
	// The worker's 503 comes before the file is sent: it is asked every half minute while the Mac is busy.
	req.Header.Set("Expect", "100-continue")
	res, err := c.send(req)
	if err != nil {
		return workerapi.Tune{}, err
	}
	defer func() { _ = res.Body.Close() }()
	var tune workerapi.Tune
	err = decodeAnswer(res, &tune)
	return tune, err
}

// Take asks how far a take is.
func (c *Client) Take(ctx context.Context, id string) (workerapi.Take, error) {
	var t workerapi.Take
	err := c.json(ctx, http.MethodGet, workerapi.TakePath(url.PathEscape(id)), nil, &t)
	return t, err
}

// Stop ends a take.
func (c *Client) Stop(ctx context.Context, id string) (workerapi.Take, error) {
	var t workerapi.Take
	err := c.json(ctx, http.MethodPost, workerapi.StopPath(url.PathEscape(id)), nil, &t)
	return t, err
}

// Audio copies a finished take's MP3 to dst.
func (c *Client) Audio(ctx context.Context, id string, dst io.Writer) error {
	res, err := c.do(ctx, http.MethodGet, workerapi.AudioPath(url.PathEscape(id)), nil)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	_, err = io.Copy(dst, res.Body)
	return err
}
