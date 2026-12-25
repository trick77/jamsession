package main

import (
	"context"
	"fmt"

	"github.com/trick77/toolkit/fal"
	"github.com/trick77/toolkit/tavily"

	"github.com/trick77/jamsession/backend/internal/api"
)

// imager makes covers through fal: square, as JPEG (the picture also goes into every MP3's tags).
type imager struct{ c *fal.Client }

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
		return api.Image{}, err
	}
	data, mime, err := i.c.Fetch(ctx, img.URL)
	if err != nil {
		return api.Image{}, fmt.Errorf("fetch the picture: %w", err)
	}
	out := api.Image{Data: data, Mime: mime, Model: img.Model}
	if img.Priced {
		out.CostNanoUSD = img.CostNanoUSD
	}
	return out, nil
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
