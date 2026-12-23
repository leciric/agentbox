package incus

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"path/filepath"
	"reflect"
	"slices"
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
		if r.URL.Path == "/1.0/instances" {
			mu.Lock()
			asked = append(asked, r.URL.Query().Get("recursion"))
			mu.Unlock()
			metadata = listing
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
	full, err := Client{}.Instances(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"1", "2"}; !slices.Equal(asked, want) {
		t.Errorf("Incus was asked with recursion %q, want %q", asked, want)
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
}
