//go:build !linux

package state

import "errors"

// freeSpace measures nothing off Linux, where no daemon runs.
func freeSpace(string) (int64, error) { return 0, errors.ErrUnsupported }
