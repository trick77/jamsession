package app

import (
	"context"
	"io"
	"net/http"
	"path"
	"strings"

	"github.com/trick77/ship/kit/httpx"
	"github.com/trick77/ship/kit/logging"

	"github.com/trick77/jamsession/backend/internal/store"
)

// maxTagCover bounds the picture a download's tag carries: far above any cover the image service makes, and far
// below the size at which the tag itself would be refused and the download with it.
const maxTagCover = 32 << 20

// coverExts are the extensions a cover's file can have (api.CoverName).
var coverExts = []string{"jpg", "png", "webp"}

// imageType is the media type of a cover's file by its extension; empty for a file that is no cover.
func imageType(name string) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".jpg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".webp":
		return "image/webp"
	}
	return ""
}

func (a *App) coverImage(w http.ResponseWriter, r *http.Request) {
	cover, err := a.Store.Cover(r.Context(), r.PathValue("id"))
	if err != nil {
		failed(w, r, err, "could not read the cover")
		return
	}
	if cover.File == "" {
		httpx.WriteError(w, http.StatusNotFound, "no picture yet")
		return
	}
	// Only what is known to be a picture is sent under this route, whatever name the row holds.
	mime := imageType(cover.File)
	if mime == "" {
		a.Log.WarnContext(r.Context(), "cover file of no known kind", "cover", cover.ID, "file", cover.File)
		httpx.WriteError(w, http.StatusNotFound, "no picture")
		return
	}
	f, err := a.open(cover.File)
	if err != nil {
		a.Log.WarnContext(r.Context(), "cover file not opened", "cover", cover.ID, logging.Err(err))
		httpx.WriteError(w, http.StatusNotFound, "no picture")
		return
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		httpx.ServerError(w, r, err, "could not read the picture")
		return
	}
	w.Header().Set("Content-Type", mime)
	// A cover's picture never changes: an edit is a new cover with its own id.
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	// The type is the one set above, never one guessed from the bytes.
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, "", info.ModTime(), f)
}

// coverPicture is the picture of the song's current cover and its media type, for a download's tag; nil when there
// is none. A picture that cannot be read is left out and logged: the song downloads without it rather than not at
// all.
func (a *App) coverPicture(ctx context.Context, song store.Song) ([]byte, string) {
	if song.CoverID == "" {
		return nil, ""
	}
	cover, err := a.Store.Cover(ctx, song.CoverID)
	if err != nil {
		a.Log.WarnContext(ctx, "cover not read for the download", "cover", song.CoverID, logging.Err(err))
		return nil, ""
	}
	mime := imageType(cover.File)
	if mime == "" {
		// No picture yet, or a file of no known kind.
		return nil, ""
	}
	f, err := a.open(cover.File)
	if err != nil {
		a.Log.WarnContext(ctx, "cover file not opened for the download", "cover", cover.ID, logging.Err(err))
		return nil, ""
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxTagCover+1))
	if err != nil || len(data) == 0 || len(data) > maxTagCover {
		a.Log.WarnContext(ctx, "cover file left out of the download", "cover", cover.ID, "bytes", len(data), logging.Err(err))
		return nil, ""
	}
	return data, mime
}
