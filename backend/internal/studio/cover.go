package studio

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/trick77/toolkit/llmwire"

	"github.com/trick77/jamsession/backend/internal/api"
	"github.com/trick77/jamsession/backend/internal/store"
)

const (
	// pictureMin is the least a prompt for a new picture needs to name a medium and a subject; an edit can be
	// three words.
	pictureMin = 30
	editMin    = 8
	// pictureMax is well below what the image service takes; a prompt this long has stopped being a list of
	// visual facts.
	pictureMax = 1500
)

// What a picture spells, as the model answers it. spellSame is an edit's answer only: the wish is not about the
// writing.
const (
	spellNone        = "none"
	spellTitle       = "title"
	spellTitleArtist = "title+artist"
	spellSame        = "same"
)

// CoverBriefRequest asks for what a cover should show.
type CoverBriefRequest struct {
	// SongID is the song the call is recorded under.
	SongID string
	// Title and Artist are the song's; either may be empty.
	Title  string
	Artist string
	// Lyrics are where the picture's subject comes from.
	Lyrics string
	// StyleSummary is how the song sounds, in the reader's words.
	StyleSummary string
	// ArtistLook is what the artist's covers look like, where the song has an artist with a profile.
	ArtistLook string
	// Instruction is the person's wish for the picture, or for the change to it; empty for none.
	Instruction string
	// Base is the cover to change; nil for a new picture.
	Base *store.Cover
	// Lettering asks for the title set into a new picture. A changed picture keeps the writing its base has unless
	// the instruction is about it, whatever this says and whatever the title is by now.
	Lettering bool
	// Exclusions are things the song must never have, in the person's words.
	Exclusions []string
}

// CoverBrief writes what the image model is given for a cover: the whole picture for a new one, only the change
// for one that is edited. What the picture is to spell is decided here and not left to the prompt alone: the
// title, exactly as it is, plus the artist's name only where the instruction asks for it.
func (s *Studio) CoverBrief(ctx context.Context, req CoverBriefRequest) (api.CoverRequest, error) {
	title, artist := oneLine(req.Title), oneLine(req.Artist)
	edit := req.Base != nil
	if edit && strings.TrimSpace(req.Instruction) == "" {
		return api.CoverRequest{}, errors.New("studio: no change to the cover named")
	}
	if !edit && strings.TrimSpace(req.Lyrics+req.Instruction+req.StyleSummary+title) == "" {
		return api.CoverRequest{}, errors.New("studio: nothing to picture")
	}
	var out api.CoverRequest
	err := s.ask(ctx, req.SongID, PromptCover, coverSystem, coverUser(req), func(raw string, last bool) error {
		var a struct {
			Summary text   `json:"summary"`
			Prompt  text   `json:"prompt"`
			Text    string `json:"text"`
		}
		if err := decode(raw, &a); err != nil {
			return err
		}
		summary := swiss(oneLine(stripPictographs(string(a.Summary))))
		if summary == "" {
			return errors.New("the summary is missing")
		}
		prompt := oneLine(stripPictographs(string(a.Prompt)))
		least := pictureMin
		if edit {
			least = editMin
		}
		switch n := utf8.RuneCountInString(prompt); {
		case n < least:
			return errors.New("the prompt is missing or says too little")
		case n > pictureMax:
			return fmt.Errorf("the prompt is too long; at most %d characters", pictureMax)
		}

		spell := spelling(req, a.Text, title, artist)
		lettering := ""
		switch spell {
		case spellSame:
			// Not re-lettered, even when the song was renamed since: the picture still spells the old words.
			lettering = req.Base.Lettering
		case spellTitle:
			lettering = title
		case spellTitleArtist:
			lettering = title + "\n" + artist
		}
		// An edit that leaves the writing as it is need not repeat it; every other picture with writing must be
		// told the exact words, or the image model makes some up. Writing that is to be the same words but is
		// misspelt or missing on the picture is not left as it is.
		said := !edit || (spell != spellSame && (lettering != req.Base.Lettering || misread(req.Base, lettering)))
		if lettering != "" && said {
			words := []string{title}
			if spell == spellTitleArtist {
				words = append(words, artist)
			}
			for _, w := range words {
				if quoted(prompt, w) {
					continue
				}
				if !last {
					return fmt.Errorf("the prompt must give the lettering exactly as %q, in double quotes, letter for letter", w)
				}
				if edit {
					prompt += fmt.Sprintf(`. Set the lettering to "%s", spelt exactly, in the same place and letterform`, w)
				} else {
					prompt += fmt.Sprintf(`, the words "%s" lettered as part of the artwork, spelt exactly, no other text`, w)
				}
			}
		}
		if lettering == "" && !edit && !strings.Contains(strings.ToLower(prompt), "no text") {
			// The model that paints pictures without writing turns any room for it into gibberish.
			prompt += ", no text, no letters, no logo"
		}
		out = api.CoverRequest{Summary: summary, Prompt: prompt, Lettering: lettering}
		if edit {
			out.BaseID = req.Base.ID
		}
		return nil
	})
	return out, err
}

// spelling decides what the picture spells, from what was asked and what the model answered. A new picture spells
// the title when lettering was asked for and there is a title; the model only adds the artist. An edit follows the
// model, which read the instruction: only an answer that names what the picture is to spell changes the writing,
// any other (the wish is not about it, or nothing clear) keeps what the base has.
func spelling(req CoverBriefRequest, answered, title, artist string) string {
	answered = strings.ReplaceAll(strings.ToLower(strings.TrimSpace(answered)), " ", "")
	withArtist := answered == spellTitleArtist && artist != ""
	if req.Base == nil {
		switch {
		case !req.Lettering || title == "":
			return spellNone
		case withArtist:
			return spellTitleArtist
		}
		return spellTitle
	}
	switch {
	case answered != spellNone && answered != spellTitle && answered != spellTitleArtist:
		return spellSame
	case answered == spellNone || title == "":
		return spellNone
	case withArtist:
		return spellTitleArtist
	}
	return spellTitle
}

// misread reports whether the base picture was looked at and does not spell those words: they are misspelt on
// it, or missing.
func misread(base *store.Cover, lettering string) bool {
	return base.Hue >= 0 && !sameLettering(base.Read, lettering)
}

// quoted reports whether the prompt gives those words in quotes, letter for letter.
func quoted(prompt, words string) bool {
	for _, q := range [][2]string{{`"`, `"`}, {`“`, `”`}, {`„`, `“`}, {`«`, `»`}} {
		if strings.Contains(prompt, q[0]+words+q[1]) {
			return true
		}
	}
	return false
}

// Look reads a finished cover: what is written on it and its main colour as a hue from 0 to 359. lettering is what
// it should spell. Writing that says the same but for case and spacing is returned as the lettering itself, so
// that a title set in capitals does not read as misspelt. It implements api.Looker.
func (s *Studio) Look(ctx context.Context, songID string, img []byte, mime, lettering string) (string, int, error) {
	if len(img) == 0 {
		return "", 0, errors.New("studio: no picture to look at")
	}
	if mime = strings.TrimSpace(mime); mime == "" {
		mime = "image/jpeg"
	}
	msgs := []llmwire.Message{
		llmwire.System(lookSystem),
		{Role: llmwire.RoleUser, Parts: []llmwire.Part{
			{Kind: llmwire.PartText, Text: lookUser(lettering)},
			{Kind: llmwire.PartImage, URL: "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(img)},
		}},
	}
	var read string
	var hue int
	err := s.askWith(ctx, songID, PromptLook, msgs, func(raw string, _ bool) error {
		var a struct {
			Text text  `json:"text"`
			Hue  angle `json:"hue"`
		}
		if err := decode(raw, &a); err != nil {
			return err
		}
		if !a.Hue.set {
			return errors.New(`"hue" is missing; give the main colour as a number from 0 to 359`)
		}
		hue = cleanHue(a.Hue.deg)
		read = oneLine(string(a.Text))
		if sameLettering(read, lettering) {
			read = lettering
		}
		return nil
	})
	if err != nil {
		return "", 0, err
	}
	return read, hue, nil
}

// sameLettering reports whether two writings say the same but for case and spacing.
func sameLettering(a, b string) bool {
	return strings.EqualFold(strings.Join(strings.Fields(a), " "), strings.Join(strings.Fields(b), " "))
}
