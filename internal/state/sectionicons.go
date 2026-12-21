package state

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"
)

// A sidebar section's icon, in place of its folder: an emoji, one of the
// app's symbols, or an image, the way a project's chosen icon is one
// (projecticons.go), with the same limits. A section with no row draws the
// folder, which is what resetting goes back to. The colour still applies:
// the app draws a symbol in it, and keeps it as the row's tint for the rest.

// The kinds of section icon.
const (
	SectionIconEmoji  = "emoji"
	SectionIconSymbol = "symbol"
	SectionIconImage  = "image"
)

// SectionIconSymbols are the app's symbols a section's icon can be, by name:
// desktop/src/renderer/lib/sectionIcons.ts draws each, and its test checks
// the two lists are the same.
var SectionIconSymbols = []string{
	"folder", "star", "heart", "bookmark", "flag", "rocket", "zap", "flame",
	"briefcase", "building", "home", "globe", "code", "terminal", "bug", "flask",
	"package", "layers", "database", "server", "cloud", "smartphone", "book", "graduation-cap",
	"palette", "music", "camera", "gamepad", "shield", "lock", "wrench", "archive",
}

// SectionIconRef is what a section list carries about its icon: the kind,
// the emoji or symbol itself, and a version that changes with it. An
// image's bytes are read on their own (SectionIcon).
type SectionIconRef struct {
	// Kind is "" for the folder, or SectionIconEmoji, SectionIconSymbol or
	// SectionIconImage.
	Kind string
	// Value is the emoji or the symbol's name; "" for an image.
	Value string
	// Version is when it last changed, in unix ms; 0 for the folder.
	Version int64
}

// SectionIcon is a section's icon with an image's bytes.
type SectionIcon struct {
	SectionIconRef
	Image []byte
	MIME  string
}

// SectionIcon returns a section's icon; ok is false for the folder. A
// section that doesn't exist is ErrNotFound.
func (s *Store) SectionIcon(ctx context.Context, id string) (SectionIcon, bool, error) {
	if _, err := s.Section(ctx, id); err != nil {
		return SectionIcon{}, false, err
	}
	var ic SectionIcon
	err := s.db.QueryRowContext(ctx, `SELECT kind, value, image, mime, updated_at FROM section_icons WHERE section = ?`, id).
		Scan(&ic.Kind, &ic.Value, &ic.Image, &ic.MIME, &ic.Version)
	if errors.Is(err, sql.ErrNoRows) {
		return SectionIcon{}, false, nil
	}
	if err != nil {
		return SectionIcon{}, false, err
	}
	return ic, true, nil
}

// SetSectionIcon keeps the icon the user picked for a section: kind is
// SectionIconEmoji or SectionIconSymbol with value, or SectionIconImage with
// image and mime. The emoji and the image are checked by the caller
// (projecticon.ParseEmoji, ParseImage); a symbol is checked here.
func (s *Store) SetSectionIcon(ctx context.Context, id, kind, value string, image []byte, mime string, now time.Time) (Section, error) {
	switch kind {
	case SectionIconEmoji:
		if value == "" {
			return Section{}, errors.New("a section's emoji icon needs an emoji")
		}
		image, mime = nil, ""
	case SectionIconSymbol:
		if !slices.Contains(SectionIconSymbols, value) {
			return Section{}, fmt.Errorf("%q isn't one of the symbols a section's icon can be", value)
		}
		image, mime = nil, ""
	case SectionIconImage:
		if len(image) == 0 || mime == "" {
			return Section{}, errors.New("a section's image icon needs an image")
		}
		value = ""
	default:
		return Section{}, fmt.Errorf("a section's icon is an emoji, a symbol or an image, not %q", kind)
	}
	// The insert names a section that must exist: the foreign key refuses
	// one that doesn't, which is reported as not found rather than as SQL.
	if _, err := s.Section(ctx, id); err != nil {
		return Section{}, err
	}
	// Never backwards, and never the same version twice for two icons,
	// which the app's cache would take for one.
	if _, err := s.db.ExecContext(ctx, `INSERT INTO section_icons (section, kind, value, image, mime, updated_at) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (section) DO UPDATE SET kind = excluded.kind, value = excluded.value, image = excluded.image,
			mime = excluded.mime, updated_at = max(excluded.updated_at, updated_at + 1)`,
		id, kind, value, image, mime, now.UnixMilli()); err != nil {
		if _, gone := s.Section(ctx, id); errors.Is(gone, ErrNotFound) {
			return Section{}, gone
		}
		return Section{}, err
	}
	return s.Section(ctx, id)
}

// ResetSectionIcon goes back to the folder.
func (s *Store) ResetSectionIcon(ctx context.Context, id string) (Section, error) {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM section_icons WHERE section = ?`, id); err != nil {
		return Section{}, err
	}
	return s.Section(ctx, id)
}
