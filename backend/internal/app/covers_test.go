package app

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/trick77/jamsession/backend/internal/api"
	"github.com/trick77/jamsession/backend/internal/store"
)

func TestCoverImage(t *testing.T) {
	r := newRig(t)
	s := r.newSong("A", "T")
	for ext, mime := range map[string]string{"jpg": "image/jpeg", "png": "image/png", "webp": "image/webp"} {
		c := r.newCover(s.ID, ext, "0123456789")
		path := "/api/covers/" + c.ID + "/image"
		w := r.do(http.MethodGet, path, nil)
		r.want(w, http.StatusOK)
		if w.Body.String() != "0123456789" {
			t.Fatalf("%s: body %q, want the picture", ext, w.Body.String())
		}
		for header, want := range map[string]string{
			"Content-Type":   mime,
			"Cache-Control":  "public, max-age=31536000, immutable",
			"Content-Length": "10",
		} {
			if got := w.Header().Get(header); got != want {
				t.Errorf("%s: %s %q, want %q", ext, header, got, want)
			}
		}
		// A browser that has the picture asks whether it is still the same.
		modified := w.Header().Get("Last-Modified")
		if modified == "" {
			t.Fatalf("%s: no Last-Modified", ext)
		}
		if w = r.do(http.MethodGet, path, nil, "If-Modified-Since", modified); w.Code != http.StatusNotModified {
			t.Errorf("%s: revalidation: status %d, want 304", ext, w.Code)
		}
	}

	// The type follows the name, whatever its case.
	upper := r.newCover(s.ID, "", "")
	r.write("covers/UPPER.PNG", "picture")
	r.setPicture(upper, "covers/UPPER.PNG")
	if got := r.do(http.MethodGet, "/api/covers/"+upper.ID+"/image", nil).Header().Get("Content-Type"); got != "image/png" {
		t.Errorf("Content-Type of an upper-case name: %q, want image/png", got)
	}

	// Queued: no picture yet. And no such cover.
	queued := r.newCover(s.ID, "", "")
	r.want(r.do(http.MethodGet, "/api/covers/"+queued.ID+"/image", nil), http.StatusNotFound)
	r.want(r.do(http.MethodGet, "/api/covers/nope/image", nil), http.StatusNotFound)
}

func TestCoverImage_NeverOutsideTheDataDirectory(t *testing.T) {
	r := newRig(t)
	s := r.newSong("A", "T")
	good := r.newCover(s.ID, "jpg", "picture")
	c := r.newCover(s.ID, "", "")
	r.write("../secret.png", "not for the LAN")
	outside := filepath.Join(filepath.Dir(r.dataDir), "secret.png")
	if err := os.Symlink(outside, filepath.Join(r.dataDir, "covers", "link.png")); err != nil {
		t.Fatal(err)
	}
	// A file below the directory that is no picture: the route sends pictures only.
	r.write("covers/notes.html", "<script>")
	if err := os.Mkdir(filepath.Join(r.dataDir, "covers", "dir.png"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{
		"../secret.png",
		"covers/../../secret.png",
		outside,             // absolute
		"covers/link.png",   // a symlink out of the directory
		"covers/gone.png",   // not there
		"covers/dir.png",    // a directory
		"covers/notes.html", // not a picture
	} {
		r.setPicture(c, name)
		// The download of a song with such a cover goes through, without the picture.
		if err := r.st.UseCover(t.Context(), s.ID, c.ID); err != nil {
			t.Fatal(err)
		}
		w := r.do(http.MethodGet, "/api/covers/"+c.ID+"/image", nil)
		if w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), "not for the LAN") {
			t.Errorf("a cover stored as %q: status %d body %q, want 404", name, w.Code, w.Body.String())
		}
		r.want(r.do(http.MethodGet, "/api/takes/"+s.rec.Takes[0].ID+"/download", nil), http.StatusOK)
		if got := r.tagger.got; got.Cover != nil || got.CoverMIME != "" {
			t.Errorf("a cover stored as %q: the tag carries %q (%s)", name, got.Cover, got.CoverMIME)
		}
	}
	// The same cover with a name inside the directory is served: the refusals above were about the names.
	r.setPicture(c, good.File)
	r.want(r.do(http.MethodGet, "/api/covers/"+c.ID+"/image", nil), http.StatusOK)
}

func TestDeleteSong_Covers(t *testing.T) {
	r := newRig(t)
	s := r.newSong("A", "T")
	other := r.newSong("B", "U")
	done := r.newCover(s.ID, "jpg", "picture")
	kept := r.newCover(other.ID, "jpg", "another's")
	// A picture written in this very moment has its file but not yet its name in the row, and the row does not
	// say which kind it is.
	unnamed := r.newCover(s.ID, "", "")
	for _, ext := range []string{"jpg", "png", "webp"} {
		r.write(api.CoverName(unnamed.ID, ext), "written")
	}
	// A cover whose file is already gone must not stop the delete.
	missing := r.newCover(s.ID, "", "")
	r.setPicture(missing, "covers/missing.png")
	// A name that points out of the directory is never followed.
	r.write("../precious.png", "not ours")
	r.setPicture(r.newCover(s.ID, "", ""), "../precious.png")

	r.want(r.do(http.MethodDelete, "/api/songs/"+s.ID, nil), http.StatusNoContent)
	r.gone(done.File)
	for _, ext := range []string{"jpg", "png", "webp"} {
		r.gone(api.CoverName(unnamed.ID, ext))
	}
	if _, err := os.Stat(filepath.Join(r.dataDir, filepath.FromSlash(kept.File))); err != nil {
		t.Fatalf("another song's picture: %v", err)
	}
	if _, err := os.Stat(filepath.Join(r.dataDir, "..", "precious.png")); err != nil {
		t.Fatalf("a file outside the data directory was removed: %v", err)
	}
	if _, err := r.st.Cover(t.Context(), done.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("cover after delete: %v, want not found", err)
	}

	// Covers that cannot be stopped keep the song and its pictures: deleted under them, a picture would be paid
	// for and written for nothing.
	r.painter.err = errors.New("database is locked")
	r.want(r.do(http.MethodDelete, "/api/songs/"+other.ID, nil), http.StatusInternalServerError)
	r.stored(other.ID)
	if _, err := os.Stat(filepath.Join(r.dataDir, filepath.FromSlash(kept.File))); err != nil {
		t.Fatalf("the picture of a song that stays: %v", err)
	}

	// Without a painter there is nothing to stop, and the pictures go all the same.
	r.app.Painter = nil
	before := r.cancels.all()
	r.want(r.do(http.MethodDelete, "/api/songs/"+other.ID, nil), http.StatusNoContent)
	r.gone(kept.File)
	want := slices.Concat(before, []string{"answer " + other.ID, "recording " + other.ID, "tune " + other.ID})
	if got := r.cancels.all(); !slices.Equal(got, want) {
		t.Fatalf("cancelled %v, want %v", got, want)
	}
}

func TestDownload_AlbumAndCover(t *testing.T) {
	r := newRig(t)
	s := r.newSong("Die Weichen", "Nachtzug")
	first := r.newSong("Die Weichen", "Abfahrt")
	path := "/api/takes/" + s.rec.Takes[0].ID + "/download"
	// The second track of the album.
	for _, id := range []string{first.ID, s.ID} {
		if err := r.st.SetAlbum(t.Context(), id, "Gleis 7"); err != nil {
			t.Fatal(err)
		}
	}

	// On an album, without a cover yet.
	r.want(r.do(http.MethodGet, path, nil), http.StatusOK)
	if got := r.tagger.got; got.Album != "Gleis 7" || got.Track != 2 || got.Cover != nil || got.CoverMIME != "" {
		t.Fatalf("tag %+v, want album Gleis 7, track 2 and no picture", got)
	}

	// A cover that is not the song's current one is not the file's.
	old := r.newCover(s.ID, "jpg", "old picture")
	r.want(r.do(http.MethodGet, path, nil), http.StatusOK)
	if got := r.tagger.got; got.Cover != nil {
		t.Fatalf("the tag carries a picture nobody chose: %q", got.Cover)
	}

	for ext, mime := range map[string]string{"jpg": "image/jpeg", "png": "image/png", "webp": "image/webp"} {
		c := r.newCover(s.ID, ext, "picture "+ext)
		if err := r.st.UseCover(t.Context(), s.ID, c.ID); err != nil {
			t.Fatal(err)
		}
		w := r.do(http.MethodGet, path, nil)
		r.want(w, http.StatusOK)
		if got := r.tagger.got; string(got.Cover) != "picture "+ext || got.CoverMIME != mime || got.Album != "Gleis 7" ||
			got.Track != 2 || got.Title != "Nachtzug" || got.Artist != "Die Weichen" || got.Lyrics == "" {
			t.Errorf("%s: tag %+v, want the picture as %s beside everything else", ext, got, mime)
		}
		if got, want := w.Body.String(), "TAGGED:"+s.audio; got != want {
			t.Errorf("%s: body %q, want %q", ext, got, want)
		}
	}

	// Chosen but not painted yet, and one whose file is gone or empty: the song downloads without a picture.
	queued := r.newCover(s.ID, "", "")
	lost := r.newCover(s.ID, "", "")
	r.setPicture(lost, "covers/lost.jpg")
	empty := r.newCover(s.ID, "png", "")
	for name, id := range map[string]string{"queued": queued.ID, "lost": lost.ID, "empty": empty.ID} {
		if err := r.st.UseCover(t.Context(), s.ID, id); err != nil {
			t.Fatal(err)
		}
		r.want(r.do(http.MethodGet, path, nil), http.StatusOK)
		if got := r.tagger.got; got.Cover != nil || got.CoverMIME != "" || got.Album != "Gleis 7" {
			t.Errorf("%s: tag %+v, want no picture and the album", name, got)
		}
	}

	// Back on a cover with a picture, the tag has it again.
	if err := r.st.UseCover(t.Context(), s.ID, old.ID); err != nil {
		t.Fatal(err)
	}
	r.want(r.do(http.MethodGet, path, nil), http.StatusOK)
	if got := r.tagger.got; string(got.Cover) != "old picture" {
		t.Fatalf("tag picture %q, want the chosen cover's", got.Cover)
	}
}
