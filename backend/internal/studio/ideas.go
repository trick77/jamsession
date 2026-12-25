package studio

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// ideaRunes caps one idea: it sits on a button.
const ideaRunes = 80

// IdeasRequest asks for song ideas for the start page.
type IdeasRequest struct {
	// Recent are ideas suggested before, newest first: none of them comes again.
	Recent []string
	// Titles are the titles of songs that exist: their subjects are taken too.
	Titles []string
	// Day is the day the ideas are shown on, for the season.
	Day time.Time
}

// Ideas suggests three things a song could be about, each one sentence in German the conversation can begin from.
// They differ in how the lyrics will be told: one tells a story, one is for someone, one has a wink.
func (s *Studio) Ideas(ctx context.Context, req IdeasRequest) ([]string, error) {
	var out []string
	err := s.ask(ctx, "", PromptIdeas, ideasSystem, ideasUser(req), func(raw string, _ bool) error {
		var a struct {
			Story string `json:"story"`
			For   string `json:"for"`
			Wink  string `json:"wink"`
		}
		if err := decode(raw, &a); err != nil {
			return err
		}
		ideas := cleanIdeas([]string{a.Story, a.For, a.Wink}, req.Recent)
		if len(ideas) != 3 {
			return errors.New(`"story", "for" and "wink" must each hold a new idea that differs from the others and ` +
				"from the earlier ones")
		}
		for _, idea := range ideas {
			if utf8.RuneCountInString(idea) > ideaRunes {
				return fmt.Errorf("%q is too long; at most 60 characters each", idea)
			}
		}
		out = ideas
		return nil
	})
	return out, err
}

// cleanIdeas makes the ideas fit a button and drops an empty one, a repeated one and one that was suggested before.
func cleanIdeas(in, recent []string) []string {
	seen := map[string]bool{}
	for _, r := range recent {
		seen[squash(r)] = true
	}
	out := make([]string, 0, len(in))
	for _, s := range in {
		s = swiss(oneLine(stripPictographs(s)))
		s = strings.TrimSpace(strings.Trim(s, `"“”„«»*`))
		s = strings.TrimSpace(strings.TrimSuffix(s, "."))
		key := squash(s)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, s)
	}
	return out
}
