//go:build !linux

// Package runnerdisk sets a pool runner's disk up, in its container: on Linux
// only.
package runnerdisk

import (
	"errors"
	"io"
)

// Config is the disk of one runner (see runnerdisk_linux.go).
type Config struct {
	Dir      string
	Encrypt  bool
	MaxBytes int64
	Log      io.Writer
}

var errLinux = errors.New("a runner's disk is set up on Linux, in the runner's container")

// Enter fails: a runner runs in a Linux container. So do the rest.
func Enter(Config, []string, []string) error { return errLinux }
func Check(string, string, bool, io.Writer) (method, disk string, err error) {
	return "", "", errLinux
}
func ForgetKey(string) error        { return errLinux }
func List(string) ([]string, error) { return nil, errLinux }
func Remove(string) error           { return errLinux }
