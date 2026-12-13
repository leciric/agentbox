#!/bin/sh
# Makes a fresh Ubuntu WSL distro AgentBox's: run as root by `agentbox wsl init`
# (setup.go), through stdin, with the Linux user to make as $1. Safe to run
# again. What Incus itself needs is `agentbox host setup`'s, run after this.
set -eu
user="$1"

# The user AgentBox runs as, named after the Windows user, with the sudo a
# Linux user of AgentBox has: host setup and the app's Setup page use it.
if ! id "$user" >/dev/null 2>&1; then
	useradd --create-home --shell /bin/bash --groups sudo "$user"
fi
echo "$user ALL=(ALL) NOPASSWD:ALL" >/etc/sudoers.d/agentbox-wsl
chmod 0440 /etc/sudoers.d/agentbox-wsl

# systemd, which Incus runs under (the image has it on already); the user as
# the distro's default, so wsl.exe without --user is that user; and Windows's
# PATH kept out of Linux's, where its hundreds of /mnt/c entries slow every
# command lookup and can shadow Linux tools with Windows ones (git.exe).
cat >/etc/wsl.conf <<CONF
# Written by agentbox wsl init.
[boot]
systemd=true

[user]
default=$user

[interop]
appendWindowsPath=false
CONF

# gh, which the daemon signs in to GitHub with (github.GHLogin), from
# Ubuntu's universe; and zstd, which Incus imports the published base image
# (a .tar.zst) with: without it the image is unpacked to a 3 GB .tar first
# (haveZstd, internal/image).
missing=
command -v gh >/dev/null || missing="$missing gh"
command -v zstd >/dev/null || missing="$missing zstd"
if [ -n "$missing" ]; then
	apt-get update -q
	# shellcheck disable=SC2086 # one package a word
	DEBIAN_FRONTEND=noninteractive apt-get install -y -q --no-install-recommends $missing
fi

echo "configured $user"
