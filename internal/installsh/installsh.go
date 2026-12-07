// Package installsh holds the scripts that install AgentBox with one line:
// install.sh, on Linux and on a Mac (curl -fsSL
// https://github.com/leciric/agentbox/releases/latest/download/install.sh | sh),
// and install.ps1, on Windows (irm
// https://github.com/leciric/agentbox/releases/latest/download/install.ps1 | iex).
// They live in a Go package so that Go's tests, which CI runs, cover them:
// they run each under its shell against a fake machine. The release workflow
// (.github/workflows/release.yml) attaches both to every stable release, so
// GitHub's releases/latest/download/ serves the latest stable release's.
package installsh

import _ "embed"

// Script is install.sh.
//
//go:embed install.sh
var Script []byte

// PowerShell is install.ps1.
//
//go:embed install.ps1
var PowerShell []byte
