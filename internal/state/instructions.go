package state

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// Global instructions are what the user writes once for every agent and every
// project's chat, in every project: how they like work done, whatever the
// repository. They are folded into each brief before the project's notes
// (package brief), which is resent with every model call, so they are capped.
const (
	SettingGlobalInstructions          = "global_instructions"
	SettingGlobalInstructionsUpdatedAt = "global_instructions_updated_at"
	// MaxGlobalInstructions is how long they may be, in characters: about a
	// thousand tokens, paid again on every model call of every agent.
	MaxGlobalInstructions = 4000
)

// GlobalInstructions returns the user's instructions for every agent, "" when
// there are none, and when they were last saved (zero then).
func (s *Store) GlobalInstructions(ctx context.Context) (string, time.Time, error) {
	text, err := s.Setting(ctx, SettingGlobalInstructions)
	if err != nil {
		return "", time.Time{}, err
	}
	at, err := s.Setting(ctx, SettingGlobalInstructionsUpdatedAt)
	if err != nil {
		return "", time.Time{}, err
	}
	when, _ := time.Parse(time.RFC3339Nano, at)
	return text, when, nil
}

// SetGlobalInstructions replaces them; blank text clears them. Text over
// MaxGlobalInstructions is refused, with how far over it is.
func (s *Store) SetGlobalInstructions(ctx context.Context, text string) error {
	text = strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	if n := utf8.RuneCountInString(text); n > MaxGlobalInstructions {
		return fmt.Errorf("global instructions are %d characters, and the limit is %d: every agent is sent them with every model call, so cut %d",
			n, MaxGlobalInstructions, n-MaxGlobalInstructions)
	}
	if text == "" {
		if err := s.DeleteSetting(ctx, SettingGlobalInstructions); err != nil {
			return err
		}
		return s.DeleteSetting(ctx, SettingGlobalInstructionsUpdatedAt)
	}
	if err := s.SetSetting(ctx, SettingGlobalInstructions, text); err != nil {
		return err
	}
	return s.SetSetting(ctx, SettingGlobalInstructionsUpdatedAt, time.Now().UTC().Format(time.RFC3339Nano))
}
