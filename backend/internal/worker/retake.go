package worker

import (
	"context"
	"math"
	"math/rand/v2"
	"net/http"

	"github.com/trick77/ship/kit/httpx"

	"github.com/trick77/jamsession/backend/internal/workerapi"
)

// retakeable says whether the service's status is one a retake may start from. The service itself takes a retake of
// the song that runs and ends that song for it: here the take would be lost to the app without a word.
func retakeable(status string) bool {
	return status == "paused" || final(mapStatus(status))
}

func (s *Server) retake(w http.ResponseWriter, r *http.Request, id string) {
	var req workerapi.RetakeRequest
	if !httpx.DecodeJSON(w, r, &req, 64<<10) {
		return
	}
	if req.Count == 0 {
		req.Count = 1
	}
	switch {
	case req.Count < 1 || req.Count > 8:
		httpx.WriteError(w, http.StatusBadRequest, "count must be 1 to 8")
		return
	case req.Seconds < 0 || req.Seed < 0:
		httpx.WriteError(w, http.StatusBadRequest, "seconds and seed must not be negative")
		return
	}
	// Asked first: the service answers a POST for an unknown song with 400, which must stay a 404 here.
	src, err := s.music.session(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !retakeable(src.Status) {
		httpx.WriteError(w, http.StatusConflict, "take is still running: stop it first")
		return
	}
	key := req.Key
	if key != "" {
		key = "retake " + id + " " + key // apart from the keys of record requests
	}
	s.once(w, r, key, func() (workerapi.RecordResponse, error) { return s.startRetakes(r.Context(), id, req) })
}

// startRetakes takes the render lock and has the service start the retakes of req, one call each.
func (s *Server) startRetakes(ctx context.Context, id string, req workerapi.RetakeRequest) (workerapi.RecordResponse, error) {
	ctx, done, err := s.holdFor(ctx)
	if err != nil {
		return workerapi.RecordResponse{}, err
	}
	defer done()

	seed := req.Seed
	if seed == 0 {
		// Drawn here: unlike a new song, a retake without a seed is refused. Below 2^31 as the service's own
		// command draws it, with room for the takes that count up.
		seed = 1 + rand.Int64N(math.MaxInt32-16) // #nosec G404 -- a sampling seed, no secret
	}
	out := workerapi.RecordResponse{Takes: make([]workerapi.Take, 0, req.Count)}
	ids := make([]string, 0, req.Count)
	for i := range req.Count {
		made, err := s.music.retake(ctx, id, req.Seconds, seed+int64(i))
		if err == nil && !takeID.MatchString(made.ID) {
			err = &upstreamError{status: http.StatusBadGateway, msg: "unreadable reply"}
		}
		if err != nil {
			if len(ids) == 0 {
				s.settle(nil)
				return workerapi.RecordResponse{}, err
			}
			// The takes before this one render already and must reach the app: it gets fewer than it asked for.
			s.log.Warn("retake refused after the first: answering with what started",
				"take", id, "started", len(ids), "asked", req.Count, "err", err)
			break
		}
		t := s.take(made.ID)
		t.mu.Lock()
		t.seeded, t.seed = true, seed+int64(i)
		t.mu.Unlock()
		ids = append(ids, made.ID)
		out.Takes = append(out.Takes, workerapi.Take{ID: made.ID, Status: mapStatus(made.Status), Seed: seed + int64(i)})
	}
	s.settle(ids)
	s.log.Info("retakes started", "of", id, "count", len(ids), "first", ids[0])
	return out, nil
}
