package store

import (
	"errors"
	"testing"
)

func TestArtists(t *testing.T) {
	s := open(t)
	clock(s)
	ctx := t.Context()
	song := must[Song](t)(s.CreateSong(ctx, "Nachtzug"))
	must[Song](t)(s.CreateSong(ctx, "Bergluft"))

	a := must[Artist](t)(s.Artist(ctx, song.ArtistID))
	if a.Name != "Nachtzug" || a.Hue != -1 || a.Sound != "" || a.CreatedAt.IsZero() || !a.UpdatedAt.IsZero() {
		t.Fatalf("a new artist: %#v, want the name alone, no colour, never updated", a)
	}

	a.Name, a.Sound, a.Look, a.Voice, a.Proven, a.Hue = " Nachtzug Chur ", "warme Frauenstimme", "Nebel, Gleise", "du, leise", "Refrain zuerst", 210
	check(t, s.UpdateArtist(ctx, a))
	got := must[Artist](t)(s.Artist(ctx, a.ID))
	if got.Name != "Nachtzug Chur" || got.Sound != a.Sound || got.Look != a.Look || got.Voice != a.Voice ||
		got.Proven != a.Proven || got.Hue != 210 || got.UpdatedAt.IsZero() || !got.CreatedAt.Equal(a.CreatedAt) {
		t.Fatalf("UpdateArtist: %#v", got)
	}
	// Artists carries the whole profile, by name.
	if all := must[[]Artist](t)(s.Artists(ctx)); len(all) != 2 || all[0].Name != "Bergluft" || all[1] != got {
		t.Fatalf("Artists: %#v, want Bergluft, then the full profile of %#v", all, got)
	}

	// Another artist's name is refused however it is cased or padded, and nothing of the update is kept.
	got.Name, got.Sound = " bergLUFT ", "anders"
	if err := s.UpdateArtist(ctx, got); !errors.Is(err, ErrTaken) {
		t.Errorf("UpdateArtist to another artist's name: %v, want ErrTaken", err)
	}
	if kept := must[Artist](t)(s.Artist(ctx, a.ID)); kept.Name != "Nachtzug Chur" || kept.Sound != "warme Frauenstimme" {
		t.Errorf("a refused update was stored: %#v", kept)
	}
	// Their own name in another case is no clash.
	got.Name, got.Sound = "NACHTZUG chur", "warme Frauenstimme"
	check(t, s.UpdateArtist(ctx, got))
	if kept := must[Artist](t)(s.Artist(ctx, a.ID)); kept.Name != "NACHTZUG chur" {
		t.Errorf("recasing the own name: %#v", kept)
	}

	if err := s.UpdateArtist(ctx, Artist{ID: "nope", Name: "Bergluft"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("UpdateArtist for an unknown id: %v, want ErrNotFound", err)
	}
	if _, err := s.Artist(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Artist for an unknown id: %v, want ErrNotFound", err)
	}
	if _, err := s.ArtistPage(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("ArtistPage for an unknown id: %v, want ErrNotFound", err)
	}
}

// A name kept in lowercase takes the capitals it is given later, umlauts included, and never loses them again.
func TestNames_respelled(t *testing.T) {
	s := open(t)
	clock(s)
	ctx := t.Context()
	old := must[Song](t)(s.CreateSong(ctx, "die ärzte"))
	check(t, s.SetAlbum(ctx, old.ID, "über nacht"))
	check(t, s.SetArtist(ctx, old.ID, "Die Ärzte"))
	check(t, s.SetAlbum(ctx, old.ID, "Über Nacht"))
	got := must[Song](t)(s.Song(ctx, old.ID))
	if got.Artist != "Die Ärzte" || got.ArtistID != old.ArtistID || got.Album != "Über Nacht" || got.Track != 1 {
		t.Errorf("respelled: %#v, want the same artist and album with capitals", got)
	}
	hasty := must[Song](t)(s.CreateSong(ctx, "die ärzte"))
	if hasty.ArtistID != old.ArtistID || hasty.Artist != "Die Ärzte" {
		t.Errorf("typed in lowercase later: %#v, want the capitals kept", hasty)
	}
	other := must[Song](t)(s.CreateSong(ctx, "Bergluft"))
	if err := s.UpdateArtist(ctx, Artist{ID: other.ArtistID, Name: "DIE ÄRZTE"}); !errors.Is(err, ErrTaken) {
		t.Errorf("another artist's name with an umlaut: %v, want ErrTaken", err)
	}
}

func TestAlbums(t *testing.T) {
	s := open(t)
	clock(s)
	ctx := t.Context()
	first := must[Song](t)(s.CreateSong(ctx, "Nachtzug"))
	two := must[Song](t)(s.CreateSong(ctx, "Nachtzug"))
	three := must[Song](t)(s.CreateSong(ctx, "Nachtzug"))
	foreign := must[Song](t)(s.CreateSong(ctx, "Bergluft"))
	loose := must[Song](t)(s.CreateSong(ctx, ""))
	song := func(id string) Song { t.Helper(); return must[Song](t)(s.Song(ctx, id)) }

	if first.AlbumID != "" || first.Album != "" || first.Track != 0 {
		t.Fatalf("a new song: %#v, want no album", first)
	}
	check(t, s.SetAlbum(ctx, first.ID, " Fahrplan "))
	check(t, s.SetAlbum(ctx, two.ID, "fahrplan"))
	a, b := song(first.ID), song(two.ID)
	if a.Album != "Fahrplan" || a.Track != 1 || b.AlbumID != a.AlbumID || b.Track != 2 {
		t.Fatalf("SetAlbum: %#v %#v, want one album, tracks 1 and 2", a, b)
	}

	// A song already on the album keeps its place, and is not marked as changed.
	check(t, s.SetAlbum(ctx, first.ID, "FAHRPLAN"))
	if again := song(first.ID); again.Track != 1 || !again.UpdatedAt.Equal(a.UpdatedAt) {
		t.Errorf("SetAlbum to the song's own album: %#v, want track 1 and the song untouched", again)
	}

	// The same title under another artist, and under none, is another album.
	check(t, s.SetAlbum(ctx, foreign.ID, "Fahrplan"))
	check(t, s.SetAlbum(ctx, loose.ID, "Fahrplan"))
	f, l := song(foreign.ID), song(loose.ID)
	if f.AlbumID == a.AlbumID || l.AlbumID == a.AlbumID || l.AlbumID == f.AlbumID || f.Track != 1 || l.Track != 1 {
		t.Errorf("the same title elsewhere: %#v %#v, want an album each, track 1", f, l)
	}
	if none := must[[]Album](t)(s.Albums(ctx, "")); len(none) != 1 || none[0].ID != l.AlbumID || none[0].ArtistID != "" {
		t.Errorf("Albums without artist: %#v", none)
	}

	// Leaving frees no number: the next song goes after the highest left.
	check(t, s.SetAlbum(ctx, first.ID, ""))
	check(t, s.SetAlbum(ctx, three.ID, "Fahrplan"))
	if gone, c := song(first.ID), song(three.ID); gone.AlbumID != "" || gone.Album != "" || gone.Track != 0 || c.Track != 3 {
		t.Errorf("after leaving: %#v, then %#v, want no album, then track 3", gone, c)
	}
	check(t, s.SetAlbum(ctx, first.ID, "Nachtfahrt"))

	made := must[[]Album](t)(s.Albums(ctx, first.ArtistID))
	if len(made) != 2 || made[0].Title != "Fahrplan" || made[1].Title != "Nachtfahrt" || made[0].ArtistID != first.ArtistID ||
		made[0].CreatedAt.IsZero() {
		t.Fatalf("Albums: %#v, want the artist's two in the order made", made)
	}
	page := must[ArtistPage](t)(s.ArtistPage(ctx, first.ArtistID))
	if page.Artist.Name != "Nachtzug" || len(page.Albums) != 2 || page.Albums[0] != made[0] || page.Albums[1] != made[1] {
		t.Errorf("ArtistPage: %#v", page)
	}
	if len(page.Songs) != 3 || page.Songs[0].ID != first.ID || page.Songs[0].Album != "Nachtfahrt" || page.Songs[1].ID != three.ID ||
		page.Songs[2].ID != two.ID || page.Songs[2].Track != 2 {
		t.Errorf("ArtistPage songs: %#v, want the artist's three, the last changed first, with their albums", page.Songs)
	}
	if empty := must[ArtistPage](t)(s.ArtistPage(ctx, foreign.ArtistID)); len(empty.Songs) != 1 ||
		len(empty.Albums) != 1 || empty.Albums[0].ID != f.AlbumID {
		t.Errorf("ArtistPage of the other artist: %#v, want their one song and album", empty)
	}

	// The same artist again keeps the album; another artist, or none, does not.
	check(t, s.SetArtist(ctx, two.ID, " nachtzug "))
	if kept := song(two.ID); kept.AlbumID != a.AlbumID || kept.Track != 2 {
		t.Errorf("SetArtist to the same artist: %#v, want the album kept", kept)
	}
	check(t, s.SetArtist(ctx, two.ID, "Bergluft"))
	check(t, s.SetArtist(ctx, three.ID, ""))
	if moved, bare := song(two.ID), song(three.ID); moved.AlbumID != "" || moved.Track != 0 || moved.Artist != "Bergluft" ||
		bare.AlbumID != "" || bare.Track != 0 {
		t.Errorf("SetArtist to another artist: %#v %#v, want both off their album", moved, bare)
	}
	check(t, s.SetArtist(ctx, loose.ID, ""))
	if kept := song(loose.ID); kept.AlbumID != l.AlbumID || kept.Track != 1 {
		t.Errorf("SetArtist from none to none: %#v, want the album kept", kept)
	}

	// Songs lists them with their albums too.
	for _, sg := range must[[]Song](t)(s.Songs(ctx)) {
		if sg.ID == first.ID && (sg.Album != "Nachtfahrt" || sg.Track != 1) {
			t.Errorf("Songs: %#v, want the album and track", sg)
		}
	}
	if err := s.SetAlbum(ctx, "nope", "Fahrplan"); !errors.Is(err, ErrNotFound) {
		t.Errorf("SetAlbum for an unknown song: %v, want ErrNotFound", err)
	}
	if err := s.SetAlbum(ctx, "nope", ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("SetAlbum off for an unknown song: %v, want ErrNotFound", err)
	}
}

// The page colour is the current cover's once that is finished and looked at, else the artist's.
func TestSongHue(t *testing.T) {
	s := open(t)
	clock(s)
	ctx := t.Context()
	song := must[Song](t)(s.CreateSong(ctx, "Nachtzug"))
	bare := must[Song](t)(s.CreateSong(ctx, ""))
	hue := func(id string) int { t.Helper(); return must[Song](t)(s.Song(ctx, id)).Hue }

	if song.Hue != -1 || bare.Hue != -1 {
		t.Fatalf("new songs: hue %d and %d, want -1", song.Hue, bare.Hue)
	}
	a := must[Artist](t)(s.Artist(ctx, song.ArtistID))
	a.Hue = 210
	check(t, s.UpdateArtist(ctx, a))
	if got := hue(song.ID); got != 210 {
		t.Fatalf("without a cover: hue %d, want the artist's 210", got)
	}

	c := must[Cover](t)(s.AddCover(ctx, Cover{SongID: song.ID, Prompt: "fog"}))
	check(t, s.UseCover(ctx, song.ID, c.ID))
	if got := must[Song](t)(s.Song(ctx, song.ID)); got.CoverID != c.ID || got.Hue != 210 {
		t.Fatalf("with a queued cover: %#v, want it current and the artist's hue", got)
	}
	for _, step := range []struct {
		status string
		hue    int
		want   int
	}{
		{CoverRunning, 30, 210},
		{CoverFailed, 30, 210},
		{CoverDone, -1, 210},
		{CoverDone, 0, 0},
		{CoverDone, 359, 359},
	} {
		c.Status, c.Hue = step.status, step.hue
		check(t, s.UpdateCover(ctx, c))
		if got := hue(song.ID); got != step.want {
			t.Errorf("cover %s with hue %d: song hue %d, want %d", step.status, step.hue, got, step.want)
		}
	}
	th := must[Thread](t)(s.Thread(ctx, song.ID))
	page := must[ArtistPage](t)(s.ArtistPage(ctx, song.ArtistID))
	if th.Song.Hue != 359 || len(page.Songs) != 1 || page.Songs[0].Hue != 359 || page.Songs[0].CoverID != c.ID {
		t.Errorf("Thread and ArtistPage: %#v, %#v, want the cover's hue", th.Song, page.Songs)
	}

	// Without an artist the cover alone decides.
	d := must[Cover](t)(s.AddCover(ctx, Cover{SongID: bare.ID, Prompt: "sun"}))
	check(t, s.UseCover(ctx, bare.ID, d.ID))
	if got := hue(bare.ID); got != -1 {
		t.Errorf("no artist, cover not done: hue %d, want -1", got)
	}
	d.Status, d.Hue = CoverDone, 45
	check(t, s.UpdateCover(ctx, d))
	if got := hue(bare.ID); got != 45 {
		t.Errorf("no artist, cover done: hue %d, want 45", got)
	}
}
