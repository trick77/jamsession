package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/trick77/toolkit/fal"
	"github.com/trick77/toolkit/tavily"
	"github.com/trick77/toolkit/webfetch"

	"github.com/trick77/jamsession/backend/internal/api"
)

const (
	// fetchTries is how often a finished picture is downloaded before it is given up; fetchPause the wait between
	// two tries.
	fetchTries = 3
	fetchPause = time.Second
)

// imager makes covers through fal: square, as JPEG (the picture also goes into every MP3's tags).
type imager struct{ c *fal.Client }

// Make has the picture generated and downloads it. An error that is safe to answer with a second Make says so
// (see unsent); after any other, fal may have rendered and billed the picture.
func (i imager) Make(ctx context.Context, req api.ImageRequest) (api.Image, error) {
	// Only one of the two models can spell.
	model := fal.ModelFlux2Pro
	if req.Lettering {
		model = fal.ModelGPTImage2
	}
	r := fal.Request{Prompt: req.Prompt, Model: model, AspectRatio: "1:1", Format: "jpeg"}
	if req.Base != nil {
		r.Base = &fal.Base{Bytes: req.Base, Mime: req.BaseMime}
	}
	img, err := i.c.Generate(ctx, r)
	if err != nil {
		if neverTaken(err) {
			return api.Image{}, unsent{err}
		}
		return api.Image{}, err
	}
	data, mime, err := i.fetch(ctx, img.URL)
	if err != nil {
		return api.Image{}, fmt.Errorf("fetch the picture: %w", err)
	}
	out := api.Image{Data: data, Mime: mime, Model: img.Model}
	if img.Priced {
		out.CostNanoUSD = img.CostNanoUSD
	}
	return out, nil
}

// fetch downloads the finished picture, again when it fails: the picture is paid for, and only a download gets it
// without paying twice.
func (i imager) fetch(ctx context.Context, url string) ([]byte, string, error) {
	for try := 1; ; try++ {
		data, mime, err := i.c.Fetch(ctx, url)
		if err == nil || try == fetchTries || ctx.Err() != nil {
			return data, mime, err
		}
		pause := time.NewTimer(fetchPause)
		select {
		case <-ctx.Done():
			pause.Stop()
			return nil, "", err
		case <-pause.C:
		}
	}
}

// unsent is a failure before fal took the request: nothing is rendered or billed, so asking again is safe.
type unsent struct{ err error }

func (e unsent) Error() string { return e.err.Error() }
func (e unsent) Unwrap() error { return e.err }

// Retryable is what the painter asks an error before it has the picture made a second time.
func (e unsent) Retryable() bool { return true }

// neverTaken reports whether a failed Generate certainly left nothing queued at fal: no connection came about, or
// fal answered the submit that it is busy. A submit that got no answer may have arrived all the same, and counts
// as taken.
func neverTaken(err error) bool {
	var taken *fal.RequestError
	if errors.As(err, &taken) {
		return false
	}
	var he *fal.HTTPError
	if errors.As(err, &he) {
		return he.Stage == "submit" && (he.Status == http.StatusTooManyRequests || he.Status == http.StatusServiceUnavailable)
	}
	var op *net.OpError
	return errors.As(err, &op) && op.Op == "dial"
}

// pageChars is how much of a page is read: a song's words lie well within it, whatever stands around them.
const pageChars = 20000

// fetcher reads web pages as text.
type fetcher struct{}

func (fetcher) Fetch(ctx context.Context, url string) (string, error) {
	return webfetch.Fetch(ctx, url, webfetch.Options{MaxLength: pageChars})
}

// searcher looks things up through Tavily.
type searcher struct{ c *tavily.Client }

func (s searcher) Search(ctx context.Context, query string) ([]api.SearchResult, error) {
	found, err := s.c.Search(ctx, tavily.Query{Text: query, MaxResults: 6})
	if err != nil {
		return nil, err
	}
	out := make([]api.SearchResult, 0, len(found))
	for _, f := range found {
		out = append(out, api.SearchResult{Title: f.Title, URL: f.URL, Content: f.Content})
	}
	return out, nil
}
