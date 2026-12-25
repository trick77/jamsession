package studio

import (
	"context"
	"errors"
	"strings"

	"github.com/trick77/jamsession/backend/internal/store"
)

const (
	// profileMax keeps a part of a profile to the two or three sentences it is meant to be.
	profileMax = 600
	// provenNotes is how many notes of what has worked a profile keeps.
	provenNotes = 8
)

// ArtistRequest asks for an artist's profile to be rewritten.
type ArtistRequest struct {
	// Artist is the profile as it stands.
	Artist store.Artist
	// Text is what the person says should change, in their words.
	Text string
	// Songs are the titles of the artist's songs, for context.
	Songs []string
}

// ArtistProfile rewrites the profile from what the person says. The model answers only the parts it changes, so
// what the person did not mention stays word for word, by construction and not by the model's care. The hue
// changes only when the look names or implies a colour.
func (s *Studio) ArtistProfile(ctx context.Context, req ArtistRequest) (store.Artist, error) {
	if strings.TrimSpace(req.Text) == "" {
		return store.Artist{}, errors.New("studio: nothing said about the artist")
	}
	out := req.Artist
	err := s.ask(ctx, "", PromptArtist, artistSystem, artistUser(req), func(raw string, last bool) error {
		var a struct {
			Name   *string `json:"name"`
			Sound  *text   `json:"sound"`
			Look   *text   `json:"look"`
			Voice  *text   `json:"voice"`
			Proven *text   `json:"proven"`
			Hue    angle   `json:"hue"`
		}
		if err := decode(raw, &a); err != nil {
			return err
		}
		next := req.Artist
		changed := false
		if a.Name != nil {
			// A name cannot be taken away; an empty one is the model leaving the key in.
			if name := cleanName(*a.Name); name != "" && name != next.Name {
				next.Name, changed = name, true
			}
		}
		prose := func(dst *string, src *text) {
			if src == nil {
				return
			}
			if v := shorten(swiss(oneLine(stripPictographs(string(*src)))), profileMax); v != *dst {
				*dst, changed = v, true
			}
		}
		prose(&next.Sound, a.Sound)
		prose(&next.Look, a.Look)
		prose(&next.Voice, a.Voice)
		if a.Proven != nil {
			if v := notes(string(*a.Proven)); v != next.Proven {
				next.Proven, changed = v, true
			}
		}
		// A negative hue is the model writing "none chosen" back; the colour there is stays.
		if a.Hue.set && a.Hue.deg >= 0 {
			if h := cleanHue(a.Hue.deg); h != next.Hue {
				next.Hue, changed = h, true
			}
		}
		if !changed && !last {
			return errors.New("the answer changes nothing; work what the person said into the part it belongs to")
		}
		// A second answer that still changes nothing is taken as it is: what was said had nothing for the profile.
		out = next
		return nil
	})
	if err != nil {
		return store.Artist{}, err
	}
	return out, nil
}

// notes lays short notes out one per line, without the list markers a model puts before them.
func notes(s string) string {
	var out []string
	for line := range strings.SplitSeq(swiss(stripPictographs(s)), "\n") {
		line = oneLine(line)
		for _, bullet := range bulletMarkers {
			line = bullet.ReplaceAllString(line, "")
		}
		if line = strings.TrimSpace(strings.TrimLeft(line, "*")); line != "" {
			out = append(out, shorten(line, 160))
		}
		if len(out) == provenNotes {
			break
		}
	}
	return strings.Join(out, "\n")
}
