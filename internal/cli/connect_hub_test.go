package cli

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"agentbox/internal/api"
)

func TestConnectHubNamed(t *testing.T) {
	st := api.ConnectHubs{Hubs: []api.ConnectHub{{ID: "hub_1", Name: "Team", URL: "https://hub.example.com"}, {ID: "hub_2", Name: "Home", URL: "https://home.example.com:8443"},
		{ID: "hub_3", Name: "home", URL: "https://other.example.com"}}}
	for named, want := range map[string]string{"hub_1": "hub_1", "team": "hub_1", "hub.example.com": "hub_1", "https://HUB.example.com/": "hub_1", "home.example.com:8443": "hub_2"} {
		if h, err := connectHubNamed(st, named); err != nil || h.ID != want {
			t.Errorf("%s = %s, %v", named, h.ID, err)
		}
	}
	for named, why := range map[string]string{"Home": "more than one", "nope": "there are Team"} {
		if _, err := connectHubNamed(st, named); err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("%s: %v", named, err)
		}
	}
}

func TestPrintConnectHubs(t *testing.T) {
	var b strings.Builder
	printConnectHubs(&b, api.ConnectHubs{Hubs: []api.ConnectHub{{Name: "Team", URL: "https://hub.example.com", Error: "it can't be reached", Pools: []string{"team"}}},
		Adding: &api.ConnectHubAdding{Name: "Home", ApproveURL: "https://home.example.com/hub/account?code=x"}})
	for _, want := range []string{"not answering", "Team: it can't be reached", "Home waits to be allowed: https://home"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("no %q in:\n%s", want, b.String())
		}
	}
}

// Taking one of the account's pools out of a profile that allows every computer
// keeps the rest by name: the computers, and the account's other pools.
func TestDisallowAnAccountPool(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(api.Places{Places: []api.Place{
			{ID: "local", Kind: api.PlaceKindComputer, State: api.PlaceOnline}, {ID: "machine:connect:m2", Kind: api.PlaceKindComputer, Name: "Laptop", State: api.PlaceOffline},
			{ID: "hub:h", Kind: api.PlaceKindHub, Pools: []api.PlacePool{{ID: "pool:team", Name: "team"}, {ID: "pool:team-kata", Name: "team-kata"}}},
		}})
	}))
	defer srv.Close()
	have := api.ProfilePlaces{AllComputers: true, Default: "local", AccountPools: []string{"pool:team", "pool:team-kata"}}
	req, err := placesRequest(context.Background(), api.NewRemoteClient(srv.URL, "t"), have, nil, []string{"team"}, nil)
	if err != nil || *req.AllComputers {
		t.Fatalf("%+v %v", req, err)
	}
	slices.Sort(*req.Allowed)
	if got := strings.Join(*req.Allowed, " "); got != "local machine:connect:m2 pool:team-kata" {
		t.Fatalf("allowed = %s", got)
	}
	if got := describeProfilePlaces(have); !strings.Contains(got, "the account's pools (pool:team, pool:team-kata)") {
		t.Fatalf("described as %s", got)
	}
}
