package store

import (
	"fmt"
	"slices"
	"testing"
)

func TestIdeas(t *testing.T) {
	s := open(t)
	clock(s)
	ctx := t.Context()

	if got := must[[]Ideas](t)(s.RecentIdeas(ctx, 3)); got == nil || len(got) != 0 {
		t.Fatalf("RecentIdeas before any set: %#v, want an empty list", got)
	}
	if _, err := s.AddIdeas(ctx, nil); err == nil {
		t.Error("AddIdeas took a set without ideas")
	}

	first := must[Ideas](t)(s.AddIdeas(ctx, []string{"a", "b", "c"}))
	second := must[Ideas](t)(s.AddIdeas(ctx, []string{"d"}))
	if first.Seq == 0 || second.Seq <= first.Seq || !second.CreatedAt.After(first.CreatedAt) {
		t.Fatalf("AddIdeas: first %#v, second %#v", first, second)
	}
	got := must[[]Ideas](t)(s.RecentIdeas(ctx, 5))
	if len(got) != 2 || got[0].Seq != second.Seq || !slices.Equal(got[0].Texts, []string{"d"}) ||
		got[1].Seq != first.Seq || !slices.Equal(got[1].Texts, []string{"a", "b", "c"}) ||
		!got[1].CreatedAt.Equal(first.CreatedAt) {
		t.Fatalf("RecentIdeas: %#v", got)
	}
	if one := must[[]Ideas](t)(s.RecentIdeas(ctx, 1)); len(one) != 1 || one[0].Seq != second.Seq {
		t.Errorf("RecentIdeas with limit 1: %#v", one)
	}

	// Only the newest sets stay.
	var last Ideas
	for i := range ideasKept + 3 {
		last = must[Ideas](t)(s.AddIdeas(ctx, []string{fmt.Sprint(i)}))
	}
	all := must[[]Ideas](t)(s.RecentIdeas(ctx, 100))
	if len(all) != ideasKept || all[0].Seq != last.Seq || all[len(all)-1].Seq != last.Seq-ideasKept+1 {
		t.Errorf("after many sets: %d kept, seq %d to %d, want %d ending at %d",
			len(all), all[len(all)-1].Seq, all[0].Seq, ideasKept, last.Seq)
	}
}
