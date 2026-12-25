package incus

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lxc/incus/v7/shared/api"
)

// Light's listing never asks Incus for the instances' state, which is most of
// what a listing costs it, and says of each what the full one does. Neither
// is answered from the other's cache.
func TestLightListingAsksForNoState(t *testing.T) {
	started := time.Date(2026, 12, 23, 1, 2, 3, 0, time.UTC)
	listing := []api.InstanceFull{
		{Instance: api.Instance{Name: "ab-p-agent-01", Status: "Running", LastUsedAt: started}, State: &api.InstanceState{Processes: 7}},
		{Instance: api.Instance{Name: "ab-p-agent-02", Status: "Stopped", LastUsedAt: started.Add(time.Hour)}},
	}
	var mu sync.Mutex
	var asked []string
	socket := filepath.Join(t.TempDir(), "incus.sock")
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var metadata any = api.Server{APIExtensions: []string{"container_full"}, Environment: api.ServerEnvironment{Server: "incus"}}
		if path, ok := strings.CutPrefix(r.URL.Path, "/1.0/instances"); ok {
			mu.Lock()
			asked = append(asked, path+"?recursion="+r.URL.Query().Get("recursion"))
			mu.Unlock()
			metadata = listing
			if path != "" {
				metadata = listing[0].State
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"type": "sync", "status": "Success", "status_code": 200, "metadata": metadata})
	})}
	go func() { _ = srv.Serve(l) }()
	t.Setenv("INCUS_SOCKET", socket)
	resetShared()
	t.Cleanup(func() { _ = srv.Close(); resetShared() })

	ctx := context.Background()
	light, err := Client{}.Instances(Light(ctx))
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"?recursion=1"}; !slices.Equal(asked, want) {
		t.Errorf("for a light listing Incus was asked %q, want %q", asked, want)
	}
	full, err := Client{}.Instances(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(asked) < 2 {
		t.Error("the full listing was answered from the light one's cache")
	}
	if len(full) != 2 || full[0].State == nil {
		t.Fatalf("the full listing = %+v", full)
	}
	for i := range full {
		want := Instance{Name: full[i].Name, Status: full[i].Status, LastUsedAt: full[i].LastUsedAt}
		if !reflect.DeepEqual(light[i], want) {
			t.Errorf("light listing has %+v, want %+v", light[i], want)
		}
	}
	// A full listing just taken says what a light one would, until something
	// changes an instance.
	if _, err := (Client{}).Instances(Fresh(ctx)); err != nil {
		t.Fatal(err)
	}
	before := len(asked)
	status, err := Client{}.Statuses(ctx)
	if err != nil || status["ab-p-agent-01"] != "Running" || status["ab-p-agent-02"] != "Stopped" {
		t.Errorf("statuses from the full listing: %v, %v", status, err)
	}
	if at, err := (Client{}).Started(ctx); err != nil || !at["ab-p-agent-01"].Equal(started) {
		t.Errorf("starts from the full listing: %v, %v", at, err)
	}
	if len(asked) != before {
		t.Errorf("Incus was asked %q again for what a full listing had just said", asked[before:])
	}
	invalidateListings()
	if _, err := (Client{}).Statuses(ctx); err != nil || len(asked) != before+1 {
		t.Errorf("after a change Incus was asked %q (%v), want one light listing", asked[before:], err)
	}
}
