package state

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestSectionIcons(t *testing.T) {
	t.Parallel()
	s := openSearchStore(t)
	ctx := context.Background()
	sec, err := s.AddSection(ctx, "Clients", time.Unix(1700000000, 0))
	if err != nil {
		t.Fatal(err)
	}
	if sec.Icon != (SectionIconRef{}) {
		t.Fatalf("a new section's icon = %+v, want the folder", sec.Icon)
	}
	if _, ok, err := s.SectionIcon(ctx, sec.ID); ok || err != nil {
		t.Fatalf("SectionIcon with none = %v, %v", ok, err)
	}

	t0 := time.UnixMilli(1_000_000)
	got, err := s.SetSectionIcon(ctx, sec.ID, SectionIconSymbol, "rocket", []byte("ignored"), "image/png", t0)
	if err != nil {
		t.Fatal(err)
	}
	if got.Icon != (SectionIconRef{Kind: SectionIconSymbol, Value: "rocket", Version: t0.UnixMilli()}) {
		t.Fatalf("after a symbol: %+v", got.Icon)
	}
	ic, ok, err := s.SectionIcon(ctx, sec.ID)
	if err != nil || !ok || ic.Image != nil || ic.MIME != "" {
		t.Fatalf("a symbol keeps no image: %+v, %v, %v", ic, ok, err)
	}

	// Same millisecond, another icon: the version still moves.
	got, err = s.SetSectionIcon(ctx, sec.ID, SectionIconImage, "", []byte("png"), "image/png", t0)
	if err != nil {
		t.Fatal(err)
	}
	if got.Icon.Kind != SectionIconImage || got.Icon.Value != "" || got.Icon.Version != t0.UnixMilli()+1 {
		t.Fatalf("after an image: %+v", got.Icon)
	}
	ic, _, _ = s.SectionIcon(ctx, sec.ID)
	if string(ic.Image) != "png" || ic.MIME != "image/png" {
		t.Fatalf("image kept = %q %q", ic.Image, ic.MIME)
	}

	// The list carries the icon but not the image.
	list, err := s.Sections(ctx)
	if err != nil || len(list) != 1 || list[0].Icon != got.Icon {
		t.Fatalf("Sections = %+v, %v", list, err)
	}
	// Renaming keeps it, and answers with it.
	name := "Customers"
	upd, err := s.UpdateSection(ctx, sec.ID, SectionUpdate{Name: &name})
	if err != nil || upd.Icon != got.Icon {
		t.Fatalf("UpdateSection = %+v, %v", upd.Icon, err)
	}

	if _, err := s.SetSectionIcon(ctx, sec.ID, SectionIconEmoji, "🚀", nil, "", t0); err != nil {
		t.Fatal(err)
	}
	reset, err := s.ResetSectionIcon(ctx, sec.ID)
	if err != nil || reset.Icon != (SectionIconRef{}) {
		t.Fatalf("ResetSectionIcon = %+v, %v", reset.Icon, err)
	}

	for _, bad := range []struct{ kind, value string }{{SectionIconSymbol, "nope"}, {SectionIconEmoji, ""}, {SectionIconImage, ""}, {"gif", "x"}} {
		if _, err := s.SetSectionIcon(ctx, sec.ID, bad.kind, bad.value, nil, "", t0); err == nil {
			t.Errorf("SetSectionIcon(%q, %q) took it", bad.kind, bad.value)
		}
	}
	if _, err := s.SetSectionIcon(ctx, "missing", SectionIconEmoji, "🚀", nil, "", t0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an icon for no section = %v, want ErrNotFound", err)
	}
	if _, _, err := s.SectionIcon(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("SectionIcon of no section = %v, want ErrNotFound", err)
	}

	// Deleting the section deletes its icon with it.
	if _, err := s.SetSectionIcon(ctx, sec.ID, SectionIconImage, "", []byte("png"), "image/png", t0); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveSection(ctx, sec.ID); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM section_icons`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("icons left after the section went: %d, %v", n, err)
	}
}
