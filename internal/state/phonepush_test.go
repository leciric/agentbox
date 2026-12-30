package state_test

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"agentbox/internal/state"
)

func TestPhonePush(t *testing.T) {
	st, err := state.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	ctx := context.Background()

	p, _, err := st.AddPhone(ctx, "Pixel")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.PhonePushOf(ctx, p.ID); !errors.Is(err, state.ErrNotFound) {
		t.Fatalf("PhonePushOf before registering = %v, want ErrNotFound", err)
	}
	want := state.PhonePush{PhoneID: p.ID, Token: "ExponentPushToken[a]", Kinds: []string{"needs_you", "ci_failed"}, QuietFrom: 22 * 60, QuietTo: 7 * 60, TimeZone: "America/Sao_Paulo"}
	if err := st.SetPhonePush(ctx, want); err != nil {
		t.Fatal(err)
	}
	// Registering again replaces it, with the words of its status line.
	want.Kinds = []string{"pr_ready"}
	want.Platform, want.Labels = "android", map[string]string{"working": "{count} working"}
	if err := st.SetPhonePush(ctx, want); err != nil {
		t.Fatal(err)
	}
	got, err := st.PhonePushOf(ctx, p.ID)
	if err != nil || got.Token != want.Token || !slices.Equal(got.Kinds, want.Kinds) || got.QuietFrom != 22*60 || got.QuietTo != 7*60 || got.TimeZone != want.TimeZone ||
		got.Platform != "android" || got.Labels["working"] != "{count} working" {
		t.Fatalf("PhonePushOf = %+v, %v", got, err)
	}
	all, err := st.PhonePushes(ctx)
	if err != nil || len(all) != 1 || all[0].Phone.Name != "Pixel" || !all[0].Phone.Can(state.PhoneScopeRead) || all[0].Labels["working"] == "" {
		t.Fatalf("PhonePushes = %+v, %v", all, err)
	}

	// A token the push service gave up on is forgotten.
	if err := st.DropPushToken(ctx, want.Token); err != nil {
		t.Fatal(err)
	}
	if got, err := st.PhonePushOf(ctx, p.ID); err != nil || got.Token != "" || !slices.Equal(got.Kinds, want.Kinds) {
		t.Fatalf("PhonePushOf after DropPushToken = %+v, %v; want its choices kept, no token", got, err)
	}

	// Unpairing the phone takes its pushes with it.
	if err := st.SetPhonePush(ctx, want); err != nil {
		t.Fatal(err)
	}
	if err := st.RemovePhone(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if all, err := st.PhonePushes(ctx); err != nil || len(all) != 0 {
		t.Fatalf("PhonePushes after unpairing = %+v, %v", all, err)
	}
}

// One phone paired twice, by QR code and through Connect, is pushed to once:
// its token goes with the pairing that registered last.
func TestPhonePushTokenIsOnePhones(t *testing.T) {
	ctx := context.Background()
	st, err := state.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	a, _, err := st.AddPhone(ctx, "Pixel")
	if err != nil {
		t.Fatal(err)
	}
	b, _, err := st.AddPhone(ctx, "Pixel")
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{a.ID, b.ID} {
		if err := st.SetPhonePush(ctx, state.PhonePush{PhoneID: id, Token: "ExponentPushToken[a]", Kinds: []string{"finished"}}); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := st.PhonePushOf(ctx, a.ID); err != nil || got.Token != "" || len(got.Kinds) != 1 {
		t.Errorf("the first pairing = %+v, %v; want its choices, without the token", got, err)
	}
	if got, err := st.PhonePushByToken(ctx, "ExponentPushToken[a]"); err != nil || got.PhoneID != b.ID {
		t.Errorf("PhonePushByToken = %+v, %v; want the second", got, err)
	}
	if _, err := st.PhonePushByToken(ctx, ""); !errors.Is(err, state.ErrNotFound) {
		t.Errorf("PhonePushByToken with no token = %v, want ErrNotFound", err)
	}
	// Unpairing takes the registration with it.
	if err := st.RemovePhone(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.PhonePushOf(ctx, b.ID); !errors.Is(err, state.ErrNotFound) {
		t.Errorf("after unpairing = %v, want ErrNotFound", err)
	}
}
