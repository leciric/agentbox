package main

import (
	"strings"
	"testing"
)

func TestMakeUnit(t *testing.T) {
	unit, rf, err := makeUnit([]string{"--url", "https://hub.example.com", "--runners=2", "--runner-data", "/data/agent box", "--runner-image", "r:1"})
	if err != nil {
		t.Fatal(err)
	}
	if rf.max != 2 || rf.encryption != "required" {
		t.Errorf("flags = %+v", rf)
	}
	for _, want := range []string{
		`ExecStart=/usr/local/bin/agentbox-hub --url https://hub.example.com --runners=2 --runner-data "/data/agent box" --runner-image r:1`,
		`RequiresMountsFor="/data/agent box"`, "SupplementaryGroups=docker", unitRunnerData + "/data/agent box\n",
	} {
		if !strings.Contains(unit, want) {
			t.Errorf("no %q in\n%s", want, unit)
		}
	}
	if unit, _, err := makeUnit([]string{"--url", "https://hub.example.com"}); err != nil || strings.Contains(unit, "docker\n") && strings.Contains(unit, "SupplementaryGroups") {
		t.Errorf("a hub with no runners has Docker: %v\n%s", err, unit)
	}
	for why, args := range map[string][]string{
		"needs --runner-data":  {"--runners", "1", "--url", "https://h", "--runner-image", "r:1"},
		"needs the hub's":      {"--runners", "1", "--runner-data", "/d", "--runner-image", "r:1"},
		"can't reach the hub":  {"--runners", "1", "--runner-data", "/d", "--runner-image", "r:1", "--url", "http://127.0.0.1:8080"},
		"no runner image":      {"--runners", "1", "--runner-data", "/d", "--url", "https://h"}, // a dev build
		"disk encryption is":   {"--runners", "1", "--runner-data", "/d", "--runner-image", "r:1", "--url", "https://h", "--runner-disk-encryption", "maybe"},
		"isn't a flag":         {"pool"},
		"unknown flag: --nope": {"--nope"},
	} {
		if _, _, err := makeUnit(args); err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("%v: %v, want %q", args, err, why)
		}
	}
}

func TestUnitQuote(t *testing.T) {
	for in, want := range map[string]string{"a": "a", "a b": `"a b"`, "50%": "50%%", "$x": "$$x", `q"`: `"q\""`, "": `""`} {
		if got := unitQuote(in); got != want {
			t.Errorf("unitQuote(%q) = %s, want %s", in, got, want)
		}
	}
}
