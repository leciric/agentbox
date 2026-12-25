package state

import (
	"context"
	"testing"
	"time"
)

// A mark is good for one start: whoever starts the todo uses it up, and a
// start that failed gives it back.
func TestAStartUsesATodosSpareMarkUp(t *testing.T) {
	s := openSearchStore(t)
	ctx := context.Background()
	now := time.UnixMilli(time.Now().UnixMilli())
	todo, err := s.AddTodo(ctx, Todo{ID: "a", Project: "p", Text: "x", Spare: true, CreatedAt: now, UpdatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	get := func() Todo {
		t.Helper()
		got, err := s.TodoByID(ctx, "p", "a")
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if !get().Spare {
		t.Fatal("added without its mark")
	}
	if ok, err := s.ClaimTodo(ctx, todo, "claim:1", true, now); !ok || err != nil {
		t.Fatalf("claim: %v %v", ok, err)
	}
	if got := get(); got.Spare || !got.SpareAt.Equal(now) {
		t.Fatalf("claimed: %+v", got)
	}
	if err := s.ReleaseTodo(ctx, todo, "claim:1"); err != nil {
		t.Fatal(err)
	}
	if got := get(); !got.Spare || !got.SpareAt.IsZero() {
		t.Fatalf("given back: %+v", got)
	}
	// Unmarked since it was read: the planner's claim is refused, a start by
	// hand isn't.
	off, on := false, true
	if _, _, err := s.PatchTodo(ctx, "p", "a", TodoPatch{Spare: &off}, now); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.ClaimTodo(ctx, todo, "claim:2", true, now); ok {
		t.Fatal("the planner claimed an unmarked todo")
	}
	if ok, _ := s.ClaimTodo(ctx, todo, "claim:3", false, now); !ok {
		t.Fatal("a start by hand was refused")
	}
	if got, _, err := s.PatchTodo(ctx, "p", "a", TodoPatch{Spare: &on}, now); err != nil || !got.Spare || got.Job != "claim:3" {
		t.Fatalf("marked again: %+v, %v", got, err)
	}
}

func TestLimitHistoryKeepsWhatChanged(t *testing.T) {
	s := openSearchStore(t)
	ctx := context.Background()
	start := time.Date(2026, 6, 1, 9, 0, 0, 0, time.UTC)
	resets := start.Add(6 * 24 * time.Hour)
	add := func(after time.Duration, used float64) {
		t.Helper()
		if err := s.AddLimitPoints(ctx, "work", []LimitPoint{{Name: "seven_day", At: start.Add(after), Used: used, ResetsAt: resets}}); err != nil {
			t.Fatal(err)
		}
	}
	add(0, 0.1)
	add(time.Minute, 0.1)
	add(time.Hour, 0.2)
	got, err := s.LimitPoints(ctx, "work")
	if err != nil || len(got) != 2 || got[1].Used != 0.2 || !got[1].At.Equal(start.Add(time.Hour)) {
		t.Fatalf("points %+v, %v", got, err)
	}
	add(9*24*time.Hour, 0.3)
	if got, _ = s.LimitPoints(ctx, "work"); len(got) != 1 || got[0].Used != 0.3 {
		t.Fatalf("after nine days: %+v", got)
	}
}
