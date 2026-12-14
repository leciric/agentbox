package daemon

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/hostos"
	"agentbox/internal/state"
)

// fakeLatest stands in for useagentbox.dev, and keeps every query it got.
type fakeLatest struct {
	mu      sync.Mutex
	queries []url.Values
}

// start serves version as the latest release, and answers with the URL to
// give the daemon as its UpdateURL.
func (f *fakeLatest) start(t *testing.T, version string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet { // the pings, not the usage reports
			f.mu.Lock()
			f.queries = append(f.queries, r.URL.Query())
			f.mu.Unlock()
		}
		_, _ = w.Write([]byte(`{"version":"` + version + `","url":"https://github.com/leciric/agentbox/releases/tag/v` + version + `"}`))
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func (f *fakeLatest) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.queries)
}

// asVersion makes the daemon a release build for one test. Registered before
// startTestDaemon, so it is put back after the daemon has stopped.
func asVersion(t *testing.T, v string) {
	old := Version
	Version = v
	t.Cleanup(func() { Version = old })
}

func TestUpdateCheckFindsANewerRelease(t *testing.T) {
	t.Setenv("AGENTBOX_NO_UPDATE_CHECK", "")
	t.Setenv("DO_NOT_TRACK", "")
	asVersion(t, "0.16.0")
	var fake fakeLatest
	releases := fakeStable(t, "0.16.0", "0.17.0")
	d := startTestDaemon(t, t.TempDir(), fakeIncus, testConfig{updateURL: fake.start(t, "0.17.0"), releasesURL: releases})
	ctx := context.Background()

	waitFor(t, "the check as the daemon starts", func() bool {
		status, err := d.client.Update(ctx)
		return err == nil && status.Available != nil
	})
	status, _ := d.client.Update(ctx)
	if !status.Enabled || status.Blocked != "" || status.Current != "0.16.0" || status.CheckedAt == nil ||
		status.Available.Version != "0.17.0" || status.Available.URL != "https://github.com/leciric/agentbox/releases/tag/v0.17.0" {
		t.Errorf("Update() = %+v", status)
	}

	id, err := d.srv.store.Setting(ctx, state.SettingInstallID)
	if err != nil || !regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`).MatchString(id) {
		t.Fatalf("install ID = %q, %v; want a random UUID", id, err)
	}
	q := fake.queries[0]
	if len(q) != 4 || q.Get("install") != id || q.Get("version") != "0.16.0" || q.Get("os") == "" || q.Get("arch") == "" {
		t.Errorf("query = %v", q)
	}

	// Turning it off forgets the answer, and stops asking.
	settings, err := patchSettings(t, d, `{"updateCheck": false}`)
	if err != nil || settings.UpdateCheck {
		t.Fatalf("turning the check off = %+v, %v", settings.UpdateCheck, err)
	}
	if status, _ := d.client.Update(ctx); status.Enabled || status.Available != nil {
		t.Errorf("after turning it off, Update() = %+v", status)
	}
	before := fake.count()
	d.srv.checkForUpdate(ctx)
	if fake.count() != before {
		t.Error("a check went out with the setting off")
	}

	// Turning it back on looks again at once, but the install was counted
	// today: the ping goes once a UTC day, with the same install ID.
	if _, err := patchSettings(t, d, `{"updateCheck": true}`); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the check after turning it on", func() bool {
		status, err := d.client.Update(ctx)
		return err == nil && status.Available != nil
	})
	if fake.count() != before {
		t.Errorf("%d pings went out after turning it on, want none more today", fake.count()-before)
	}
	if got, _ := d.srv.installID(ctx); got != id {
		t.Errorf("install ID changed: %q, then %q", id, got)
	}
}

func TestUpdateCheckIsQuietWhenCurrent(t *testing.T) {
	t.Setenv("AGENTBOX_NO_UPDATE_CHECK", "")
	t.Setenv("DO_NOT_TRACK", "")
	asVersion(t, "0.17.0")
	var fake fakeLatest
	d := startTestDaemon(t, t.TempDir(), fakeIncus, testConfig{updateURL: fake.start(t, "0.17.0"), releasesURL: fakeStable(t, "0.17.0")})
	ctx := context.Background()
	waitFor(t, "the check as the daemon starts", func() bool {
		status, err := d.client.Update(ctx)
		return err == nil && status.CheckedAt != nil
	})
	if status, _ := d.client.Update(ctx); status.Available != nil {
		t.Errorf("Update() = %+v on the latest release", status)
	}
}

// TestUpdateCheckBlocked: a development build, AGENTBOX_NO_UPDATE_CHECK=1 and
// DO_NOT_TRACK=1 each keep the check from ever going out. (The names are short
// because the daemon's sockets live under t.TempDir, and a unix socket's path
// can't be long.)
func TestUpdateCheckBlocked(t *testing.T) {
	for name, env := range map[string][2]string{
		"dev":    {"", ""},
		"opt":    {"1", ""}, // AGENTBOX_NO_UPDATE_CHECK=1
		"no_dnt": {"", "1"}, // DO_NOT_TRACK=1
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("AGENTBOX_NO_UPDATE_CHECK", env[0])
			t.Setenv("DO_NOT_TRACK", env[1])
			if name != "dev" {
				asVersion(t, "0.16.0")
			}
			var fake fakeLatest
			d := startTestDaemon(t, t.TempDir(), fakeIncus, testConfig{updateURL: fake.start(t, "0.17.0")})
			ctx := context.Background()
			d.srv.checkForUpdate(ctx)
			time.Sleep(100 * time.Millisecond) // and the one Run started
			if fake.count() != 0 {
				t.Errorf("%d check(s) went out", fake.count())
			}
			status, err := d.client.Update(ctx)
			if err != nil || status.Blocked == "" || status.Available != nil {
				t.Errorf("Update() = %+v, %v", status, err)
			}
			if id, _ := d.srv.store.Setting(ctx, state.SettingInstallID); id != "" {
				t.Errorf("an install ID %q was made for a check that never runs", id)
			}
		})
	}
}

// fakeStable stands in for releases.json with these stable releases.
func fakeStable(t *testing.T, versions ...string) string {
	t.Helper()
	var list []string
	for _, v := range versions {
		list = append(list, `{"tag_name":"v`+v+`"}`)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("[" + strings.Join(list, ",") + "]"))
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// sendNow is what the daily ping does about usage: send what is pending.
func (d testDaemon) sendNow(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	install, err := d.srv.installID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	d.srv.sendUsage(ctx, install)
}

// fakeReleases stands in for releases.json, the list of releases, with one nightly.
func fakeReleases(t *testing.T, nightly string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`[{"tag_name":"v` + nightly + `","prerelease":true},
			{"tag_name":"v0.17.0"}]`))
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// TestUpdateChannel: a nightly build follows the nightly channel until told
// otherwise, and switching it to stable offers the latest stable even though
// that is a lower version.
func TestUpdateChannel(t *testing.T) {
	t.Setenv("AGENTBOX_NO_UPDATE_CHECK", "")
	t.Setenv("DO_NOT_TRACK", "")
	asVersion(t, "0.18.0-nightly.20260929.3")
	var fake fakeLatest
	d := startTestDaemon(t, t.TempDir(), fakeIncus, testConfig{
		updateURL:   fake.start(t, "0.17.0"),
		releasesURL: fakeReleases(t, "0.18.0-nightly.20260930.4"),
	})
	ctx := context.Background()

	waitFor(t, "the check as the daemon starts", func() bool {
		status, err := d.client.Update(ctx)
		return err == nil && status.Available != nil
	})
	status, _ := d.client.Update(ctx)
	if status.Channel != "nightly" || !status.Nightly || status.Available.Version != "0.18.0-nightly.20260930.4" {
		t.Errorf("on a nightly, Update() = %+v", status)
	}

	if _, err := patchSettings(t, d, `{"updateChannel": "stable"}`); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the check after switching to stable", func() bool {
		status, err := d.client.Update(ctx)
		return err == nil && status.Available != nil && status.Available.Version == "0.17.0"
	})
	if status, _ := d.client.Update(ctx); status.Channel != "stable" {
		t.Errorf("after switching, Update() = %+v", status)
	}

	if _, err := patchSettings(t, d, `{"updateChannel": "beta"}`); err == nil {
		t.Error("an unknown channel was taken")
	}
}

// TestNightlyIsNotOfferedAStableItDidNotAskFor: a nightly whose stored channel
// is stable without its user switching it there (chosen on a stable build
// before a nightly was installed over it) was offered the latest stable, a
// lower version, as an update. It waits for the next stable instead; switching
// to stable on the nightly itself still offers the way back.
func TestNightlyIsNotOfferedAStableItDidNotAskFor(t *testing.T) {
	t.Setenv("AGENTBOX_NO_UPDATE_CHECK", "")
	t.Setenv("DO_NOT_TRACK", "")
	ctx := context.Background()
	root := t.TempDir()
	asVersion(t, "0.17.0")
	var fake fakeLatest
	cfg := testConfig{updateURL: fake.start(t, "0.17.0"), releasesURL: fakeReleases(t, "0.18.0-nightly.20261028.152")}
	d := startTestDaemon(t, root, fakeIncus, cfg)
	if _, err := patchSettings(t, d, `{"updateChannel": "stable"}`); err != nil {
		t.Fatal(err)
	}
	d.stop()

	Version = "0.18.0-nightly.20261028.152"
	d = startTestDaemon(t, root, fakeIncus, cfg)
	waitFor(t, "the check as the daemon starts", func() bool {
		status, err := d.client.Update(ctx)
		return err == nil && status.CheckedAt != nil
	})
	if status, _ := d.client.Update(ctx); status.Channel != "stable" || status.Available != nil {
		t.Errorf("a nightly nobody switched to stable: Update() = %+v, want no offer", status)
	}

	if _, err := patchSettings(t, d, `{"updateChannel": "stable"}`); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the way back after switching to stable", func() bool {
		status, err := d.client.Update(ctx)
		return err == nil && status.Available != nil && status.Available.Version == "0.17.0"
	})
}

// TestUpdateLinkLeadsToTheLatestRelease reproduces the stale link: the daily
// check found 0.9.0, then 0.9.1 and 0.10.0 came out the same day. The link
// leads to 0.10.0, the newest release that isn't a prerelease, not to the
// 0.9.0 the check pinned, nor to a nightly; and the sidebar catches up.
func TestUpdateLinkLeadsToTheLatestRelease(t *testing.T) {
	t.Setenv("AGENTBOX_NO_UPDATE_CHECK", "")
	t.Setenv("DO_NOT_TRACK", "")
	asVersion(t, "0.8.0")
	var releases sync.Mutex
	list := `[{"tag_name":"v0.9.0"}]`
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		releases.Lock()
		defer releases.Unlock()
		_, _ = w.Write([]byte(list))
	}))
	t.Cleanup(gh.Close)
	var fake fakeLatest
	d := startTestDaemon(t, t.TempDir(), fakeIncus, testConfig{updateURL: fake.start(t, "0.9.0"), releasesURL: gh.URL})
	ctx := context.Background()
	waitFor(t, "the check as the daemon starts", func() bool {
		status, err := d.client.Update(ctx)
		return err == nil && status.Available != nil
	})

	releases.Lock()
	list = `[{"tag_name":"v0.11.0-nightly.20260930.1","prerelease":true},
		{"tag_name":"v0.10.0",
		 "assets":[{"name":"SHA256SUMS","browser_download_url":"https://github.com/leciric/agentbox/releases/download/v0.10.0/SHA256SUMS","size":1024}]},
		{"tag_name":"v0.9.1"},
		{"tag_name":"v0.9.0"}]`
	releases.Unlock()
	got, err := d.client.LatestRelease(ctx)
	if err != nil || got.Version != "0.10.0" || got.URL != "https://github.com/leciric/agentbox/releases/tag/v0.10.0" {
		t.Fatalf("LatestRelease() = %+v, %v; want 0.10.0's page", got, err)
	}
	// And its files, which the app updates itself from.
	if want := (api.ReleaseAsset{Name: "SHA256SUMS", URL: "https://github.com/leciric/agentbox/releases/download/v0.10.0/SHA256SUMS", Size: 1024}); len(got.Assets) != 1 || got.Assets[0] != want {
		t.Errorf("LatestRelease().Assets = %+v", got.Assets)
	}
	if status, _ := d.client.Update(ctx); status.Available == nil || status.Available.Version != "0.10.0" {
		t.Errorf("after the link, Update() = %+v", status)
	}

	// GitHub unreachable: the last find, rather than nothing.
	gh.Close()
	if got, err := d.client.LatestRelease(ctx); err != nil || got.Version != "0.10.0" || len(got.Assets) != 0 {
		t.Errorf("with GitHub down, LatestRelease() = %+v, %v", got, err)
	}
}

// TestInstallIDKeptOnTheHost: in a VM, the host's file keeps the install ID.
// An install that had one in state.db before writes it there; a VM made
// again, with an empty state.db, takes it back rather than counting as a new
// install; a file the VM can't write leaves state.db's.
func TestInstallIDKeptOnTheHost(t *testing.T) {
	file := filepath.Join(t.TempDir(), "config", "install-id")
	t.Setenv(hostos.InstallIDFileEnv, file)
	ctx := context.Background()

	d := startTestDaemon(t, t.TempDir(), fakeIncus, testConfig{})
	const before = "5b0c7d4e-1111-4222-8333-944455556666"
	if err := d.srv.store.SetSetting(ctx, state.SettingInstallID, before); err != nil {
		t.Fatal(err)
	}
	if id, err := d.srv.installID(ctx); err != nil || id != before {
		t.Fatalf("installID() = %q, %v; want state.db's", id, err)
	}
	if b, _ := os.ReadFile(file); string(b) != before+"\n" {
		t.Fatalf("the host's file holds %q", b)
	}

	again := startTestDaemon(t, t.TempDir(), fakeIncus, testConfig{})
	if id, err := again.srv.installID(ctx); err != nil || id != before {
		t.Fatalf("a new VM's installID() = %q, %v; want the host's", id, err)
	}
	if id, _ := again.srv.store.Setting(ctx, state.SettingInstallID); id != before {
		t.Errorf("state.db holds %q", id)
	}

	t.Setenv(hostos.InstallIDFileEnv, filepath.Join(file, "not-a-dir", "install-id"))
	other := startTestDaemon(t, t.TempDir(), fakeIncus, testConfig{})
	id, err := other.srv.installID(ctx)
	if err != nil || id == "" || id == before {
		t.Fatalf("with no file to keep it in: %q, %v", id, err)
	}
	if again, _ := other.srv.installID(ctx); again != id {
		t.Errorf("the ID changed from %q to %q", id, again)
	}
}

// TestPingGoesOnceADayAndChecksReadTheBucket: the checks read the release
// list, as often as they like; the ping that counts the install goes once per
// UTC day, and tries again with the next check when it failed.
func TestPingGoesOnceADayAndChecksReadTheBucket(t *testing.T) {
	t.Setenv("AGENTBOX_NO_UPDATE_CHECK", "")
	t.Setenv("DO_NOT_TRACK", "")
	asVersion(t, "0.16.0")
	var fake fakeLatest
	var lists atomic.Int32
	list := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		lists.Add(1)
		_, _ = w.Write([]byte(`[{"tag_name":"v0.17.0"}]`))
	}))
	t.Cleanup(list.Close)
	d := startTestDaemon(t, t.TempDir(), fakeIncus, testConfig{updateURL: fake.start(t, "0.17.0"), releasesURL: list.URL})
	ctx := context.Background()
	waitFor(t, "the first check", func() bool { return lists.Load() == 1 })
	if fake.count() != 1 {
		t.Fatalf("%d pings at start, want 1", fake.count())
	}
	for range 3 {
		d.srv.checkForUpdate(ctx)
	}
	if lists.Load() != 4 || fake.count() != 1 {
		t.Errorf("after 3 more checks: %d list reads, %d pings; want 4 and 1", lists.Load(), fake.count())
	}
	// A new UTC day pings again.
	if err := d.srv.store.SetSetting(ctx, settingUpdatePing, "2000-01-01"); err != nil {
		t.Fatal(err)
	}
	d.srv.checkForUpdate(ctx)
	if fake.count() != 2 {
		t.Errorf("%d pings on a new day, want 2", fake.count())
	}
}

func TestUsageRetryBacksOff(t *testing.T) {
	want := []time.Duration{time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 15 * time.Minute, 15 * time.Minute}
	for i, w := range want {
		if got := usageRetry(i + 1); got != w {
			t.Errorf("usageRetry(%d) = %v, want %v", i+1, got, w)
		}
	}
}

// TestNightlyKeepsItsChannelAfterAStableRelease: a nightly install that never
// chose a channel has it stored as the daemon starts, so it stays on nightly
// once it runs a stable release; a stored choice is never overwritten.
func TestNightlyKeepsItsChannelAfterAStableRelease(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	asVersion(t, "0.18.0-nightly.20260929.3")
	d := startTestDaemon(t, root, fakeIncus)
	waitFor(t, "the nightly channel to be stored", func() bool {
		v, _ := d.srv.store.Setting(ctx, state.SettingUpdateChannel)
		return v == "nightly"
	})
	d.stop()

	Version = "0.18.0"
	d = startTestDaemon(t, root, fakeIncus)
	if c, err := d.srv.updateChannel(ctx); err != nil || c != "nightly" {
		t.Errorf("after installing a stable release, channel = %q, %v", c, err)
	}

	if err := d.srv.store.SetSetting(ctx, state.SettingUpdateChannel, "stable"); err != nil {
		t.Fatal(err)
	}
	d.stop()
	Version = "0.18.0-nightly.20260930.4"
	d = startTestDaemon(t, root, fakeIncus)
	time.Sleep(200 * time.Millisecond)
	if v, _ := d.srv.store.Setting(ctx, state.SettingUpdateChannel); v != "stable" {
		t.Errorf("an explicit stable choice became %q", v)
	}
}

// liveReleases is releases.json that a test publishes to while the daemon runs.
type liveReleases struct {
	mu   sync.Mutex
	tags []string // newest first
	hits atomic.Int32
}

func (l *liveReleases) start(t *testing.T, tags ...string) string {
	t.Helper()
	l.tags = tags
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		l.hits.Add(1)
		l.mu.Lock()
		var list []string
		for _, tag := range l.tags {
			list = append(list, `{"tag_name":"v`+tag+`","prerelease":`+strconv.FormatBool(strings.Contains(tag, "-"))+`}`)
		}
		l.mu.Unlock()
		_, _ = w.Write([]byte("[" + strings.Join(list, ",") + "]"))
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func (l *liveReleases) publish(tag string) {
	l.mu.Lock()
	l.tags = append([]string{tag}, l.tags...)
	l.mu.Unlock()
}

// TestUpdateCheckRunsAgainEachInterval: a release published while the daemon
// runs is found by the next check, on either channel, and the apps are told
// with an update event.
func TestUpdateCheckRunsAgainEachInterval(t *testing.T) {
	t.Setenv("AGENTBOX_NO_UPDATE_CHECK", "")
	t.Setenv("DO_NOT_TRACK", "")
	for name, tc := range map[string]struct{ current, next string }{
		"stable":  {"0.17.0", "0.17.1"},
		"nightly": {"0.18.0-nightly.20261110.1", "0.18.0-nightly.20261111.2"},
	} {
		t.Run(name, func(t *testing.T) {
			asVersion(t, tc.current)
			var fake fakeLatest
			var rel liveReleases
			d := startTestDaemon(t, t.TempDir(), fakeIncus, testConfig{
				updateURL: fake.start(t, "0.17.0"), releasesURL: rel.start(t, tc.current, "0.17.0"),
				updateInterval: 20 * time.Millisecond,
			})
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			events := make(chan api.Event, 64)
			go func() {
				_ = d.client.Events(ctx, func(ev api.Event) error {
					select {
					case events <- ev:
						return nil
					case <-ctx.Done():
						return ctx.Err()
					}
				})
			}()
			waitFor(t, "the first check", func() bool {
				status, err := d.client.Update(ctx)
				return err == nil && status.CheckedAt != nil
			})
			if status, _ := d.client.Update(ctx); status.Available != nil {
				t.Fatalf("on the latest release, Update() = %+v", status)
			}
			first := rel.hits.Load()
			waitFor(t, "more checks", func() bool { return rel.hits.Load() >= first+2 })

			rel.publish(tc.next)
			waitFor(t, "the new release", func() bool {
				status, err := d.client.Update(ctx)
				return err == nil && status.Available != nil && status.Available.Version == tc.next
			})
			timeout := time.After(5 * time.Second)
			for {
				select {
				case ev := <-events:
					var status api.UpdateStatus
					if ev.Type != api.EventUpdate || json.Unmarshal(ev.Data, &status) != nil || status.Available == nil {
						continue
					}
					if status.Available.Version != tc.next {
						t.Fatalf("update event offers %s, want %s", status.Available.Version, tc.next)
					}
					return
				case <-timeout:
					t.Fatal("no update event for the new release")
				}
			}
		})
	}
}

// TestOverdueCheckGoesOutWhenAsked: a daemon whose ticker stood still while
// the computer slept checks as soon as an app reads the status, once its last
// check is older than the interval by the clock on the wall.
func TestOverdueCheckGoesOutWhenAsked(t *testing.T) {
	t.Setenv("AGENTBOX_NO_UPDATE_CHECK", "")
	t.Setenv("DO_NOT_TRACK", "")
	asVersion(t, "0.17.0")
	var fake fakeLatest
	var rel liveReleases
	d := startTestDaemon(t, t.TempDir(), fakeIncus, testConfig{updateURL: fake.start(t, "0.17.0"), releasesURL: rel.start(t, "0.17.0")})
	ctx := context.Background()
	waitFor(t, "the first check", func() bool {
		status, err := d.client.Update(ctx)
		return err == nil && status.CheckedAt != nil
	})
	rel.publish("0.17.1")

	// Not overdue: reading the status sends nothing.
	hits := rel.hits.Load()
	if _, err := d.client.Update(ctx); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if got := rel.hits.Load(); got != hits {
		t.Fatalf("a read an hour early sent %d checks", got-hits)
	}

	// Two hours ago by the wall clock, though the ticker hasn't fired.
	d.srv.updates.mu.Lock()
	d.srv.updates.triedAt = time.Now().Add(-2 * time.Hour).Round(0)
	d.srv.updates.mu.Unlock()
	if _, err := d.client.Update(ctx); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the overdue check", func() bool {
		status, err := d.client.Update(ctx)
		return err == nil && status.Available != nil && status.Available.Version == "0.17.1"
	})
}
