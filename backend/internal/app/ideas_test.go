package app

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/trick77/jamsession/backend/internal/api"
)

// fakeIdeas answers Current with set, and After with next (or err) while noting the seq it was asked with.
type fakeIdeas struct {
	set, next api.IdeaSet
	err       error
	after     []int64
}

func (f *fakeIdeas) Current(context.Context) (api.IdeaSet, error) { return f.set, f.err }

func (f *fakeIdeas) After(ctx context.Context, seq int64) (api.IdeaSet, error) {
	f.after = append(f.after, seq)
	if err := ctx.Err(); err != nil {
		return api.IdeaSet{}, err
	}
	return f.next, f.err
}

func TestIdeas(t *testing.T) {
	r := newRig(t)
	ideas := &fakeIdeas{
		set:  api.IdeaSet{Seq: 4, Ideas: []string{"alt"}, Refreshing: true},
		next: api.IdeaSet{Seq: 5, Ideas: []string{"neu"}},
	}
	r.app.Ideas = ideas

	w := r.do(http.MethodGet, "/api/ideas", nil)
	r.want(w, http.StatusOK)
	if got := decode[api.IdeaSet](t, w); got.Seq != 4 || !slices.Equal(got.Ideas, []string{"alt"}) || !got.Refreshing {
		t.Errorf("current: %#v", got)
	}
	if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control %q, want no-store: the address answers with newer ideas later", cc)
	}

	w = r.do(http.MethodGet, "/api/ideas?after=4", nil)
	r.want(w, http.StatusOK)
	if got := decode[api.IdeaSet](t, w); got.Seq != 5 || got.Refreshing || !slices.Equal(ideas.after, []int64{4}) {
		t.Errorf("after 4: %#v, asked with %v", got, ideas.after)
	}

	// Another site's page must not have ideas written; the app's own page may.
	r.want(r.do(http.MethodGet, "/api/ideas", nil, "Sec-Fetch-Site", "cross-site"), http.StatusForbidden)
	r.want(r.do(http.MethodGet, "/api/ideas", nil, "Sec-Fetch-Site", "same-origin"), http.StatusOK)

	for _, bad := range []string{"x", "-1", "1.5"} {
		r.want(r.do(http.MethodGet, "/api/ideas?after="+bad, nil), http.StatusBadRequest)
	}

	ideas.err = errors.New("store down")
	r.want(r.do(http.MethodGet, "/api/ideas", nil), http.StatusInternalServerError)
	r.want(r.do(http.MethodGet, "/api/ideas?after=4", nil), http.StatusInternalServerError)
}

// A page that left while it waited gets no answer written: there is nobody to read an error.
func TestIdeasWaitAbandoned(t *testing.T) {
	r := newRig(t)
	r.app.Ideas = &fakeIdeas{}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	w := httptest.NewRecorder()
	r.h.ServeHTTP(w, httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/ideas?after=0", nil))
	if w.Body.Len() != 0 {
		t.Errorf("body %q, want none", w.Body.String())
	}
}
