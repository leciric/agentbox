//go:build !windows

package hostwsl

import "errors"

const onWindows = false

func firmwareUEFI() bool { return false }

func openAfterLogin(string) error { return errors.New("only on Windows") }

// registeredDistros is a variable for tests.
var registeredDistros = func() ([]string, bool) { return nil, false }
