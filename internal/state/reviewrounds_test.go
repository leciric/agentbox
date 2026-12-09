package state

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestReviewRoundsAndSupersededMedia(t *testing.T) {
	st := openRemoveTest(t)
	ctx := context.Background()
	at := time.UnixMilli(time.Now().UnixMilli())
	if err := st.AddReviewRound(ctx, ReviewRound{Project: "p", Agent: "a", Finish: "f1", Tip: "abc", Media: []string{"m1"}, Notes: []int64{3}, Asked: "fix it", At: at}); err != nil {
		t.Fatal(err)
	}
	rounds, err := st.ReviewRounds(ctx, "p", "a")
	if err != nil || len(rounds) != 1 || rounds[0].Finish != "f1" || rounds[0].Media[0] != "m1" || rounds[0].Notes[0] != 3 || !rounds[0].At.Equal(at) {
		t.Fatalf("rounds = %+v (%v)", rounds, err)
	}
	// Seeing marks the latest round, once per finish.
	if err := st.AddReviewRound(ctx, ReviewRound{Project: "p", Agent: "a", Finish: "f2", At: at.Add(time.Second)}); err != nil {
		t.Fatal(err)
	}
	if ok, err := st.SeeReviewRound(ctx, "p", "a", "f3"); err != nil || !ok {
		t.Fatalf("seeing f3 = %v (%v)", ok, err)
	}
	if ok, _ := st.SeeReviewRound(ctx, "p", "a", "f3"); ok {
		t.Error("seeing f3 twice changed something")
	}
	if rounds, _ := st.ReviewRounds(ctx, "p", "a"); len(rounds) != 2 || rounds[0].Seen != "" || rounds[1].Seen != "f3" {
		t.Errorf("rounds after seeing = %+v", rounds)
	}
	if ok, _ := st.SeeReviewRound(ctx, "p", "nobody", "f"); ok {
		t.Error("seeing an agent with no round changed something")
	}
	if err := st.AddMedia(ctx, Media{ID: "m1", Project: "p", Agent: "a", Kind: "screenshot", Name: "x-after", Source: "agent", Meta: "{}", CreatedAt: at}); err != nil {
		t.Fatal(err)
	}
	if err := st.SupersedeMedia(ctx, "m1"); err != nil {
		t.Fatal(err)
	}
	if items, _ := st.Media(ctx, "p", "a"); len(items) != 0 {
		t.Errorf("superseded media is still listed: %+v", items)
	}
	if m, err := st.MediaItem(ctx, "m1"); err != nil || !m.Superseded || m.Name != "x-after" {
		t.Errorf("superseded item = %+v (%v)", m, err)
	}
	if err := st.SupersedeMedia(ctx, "m1"); !errors.Is(err, ErrNotFound) {
		t.Errorf("superseding it again = %v", err)
	}
	if err := st.DeleteMedia(ctx, "m1"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.MediaItem(ctx, "m1"); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleted superseded item = %v", err)
	}
	if err := st.removeReviewRounds(ctx, "p", "a"); err != nil {
		t.Fatal(err)
	}
	if rounds, _ := st.ReviewRounds(ctx, "p", "a"); len(rounds) != 0 {
		t.Errorf("rounds after removal = %+v", rounds)
	}
}
