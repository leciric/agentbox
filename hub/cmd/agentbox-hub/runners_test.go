package main

import (
	"strings"
	"testing"
)

func TestMakeUnit(t *testing.T) {
	unit, rf, _, err := makeUnit([]string{"--url", "https://hub.example.com", "--runners=2", "--runner-data", "/data/agent box", "--runner-image", "r:1"}, false)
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
	if unit, _, _, err := makeUnit([]string{"--url", "https://hub.example.com"}, false); err != nil || strings.Contains(unit, "docker\n") && strings.Contains(unit, "SupplementaryGroups") {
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
		if _, _, _, err := makeUnit(args, false); err == nil || !strings.Contains(err.Error(), why) {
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

// With a disk image, the hub starts after it and gets the directory in it,
// which is only there while it is mounted.
func TestMakeUnitDiskImage(t *testing.T) {
	for _, data := range [][]string{{"--runner-data", "/data/ab"}, {"--runner-data=/data/ab"}} {
		args := append([]string{"--runners", "2"}, append(data, "--url", "https://h", "--runner-image", "r:1")...)
		unit, _, dir, err := makeUnit(args, true)
		if err != nil || dir != "/data/ab" {
			t.Fatal(dir, err)
		}
		for _, want := range []string{
			"ExecStart=/usr/local/bin/agentbox-hub --runners 2 --url https://h --runner-image r:1 --runner-data /data/ab/agents/runners\n",
			"Wants=" + diskService + "\nAfter=" + diskService + "\n", unitRunnerData + "/data/ab/agents/runners\n",
		} {
			if !strings.Contains(unit, want) {
				t.Errorf("no %q in\n%s", want, unit)
			}
		}
	}
	if _, _, _, err := makeUnit([]string{"--url", "https://h"}, true); err == nil {
		t.Error("a disk image for no runners was taken")
	}
	if u := diskUnit("/data/a b"); !strings.Contains(u, `ExecStart=/usr/local/bin/agentbox-hub disk mount "/data/a b"`) || !strings.Contains(u, "Before=docker.service agentbox-hub.service") {
		t.Errorf("the disk's unit:\n%s", u)
	}
}

func TestParseSize(t *testing.T) {
	for in, want := range map[string]int64{"12g": 12 << 30, "2GB": 2 << 30, "3GiB": 3 << 30, "1T": 1 << 40, "1g": 0, "12": 0, "": 0, "12m": 0, "-3g": 0} {
		if got, err := parseSize(in); got != want || (err == nil) != (want != 0) {
			t.Errorf("parseSize(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
}
