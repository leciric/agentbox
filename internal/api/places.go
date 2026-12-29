package api

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"time"
)

// A place is anywhere a project's agents can run: this computer, another
// computer of the user's (AgentBox Connect, or a hub's account), or a pool
// behind a hub. An account profile says which places its projects may use and
// which one their new agents go to; a project may override either.
//
// A place's id is what every request and setting names it by:
//
//	local                     this computer
//	machine:connect:<id>      another computer on AgentBox Connect
//	machine:<id>              another computer of the hub account
//	pool:<name>               a connected pool, by hand or with a hub on the account
//
// "local" and "pool:<name>" are also placements (CreateAgentRequest.Placement);
// what follows "machine:" is a CreateAgentRequest.Machine.

// PlaceLocal is this computer's id, and PlaceMachinePrefix and PlacePoolPrefix
// what the others' start with.
const (
	PlaceLocal         = "local"
	PlaceMachinePrefix = "machine:"
	PlacePoolPrefix    = "pool:"
)

// EventProfiles is published, with no data, when an account profile or where
// projects' agents may run changed: read the profiles, the places and the
// projects again.
const EventProfiles = "profiles"

// Place.Kind.
const (
	PlaceKindComputer = "computer"
	PlaceKindHub      = "hub"
)

// Place.State and PlacePool.State.
const (
	// PlaceOnline is a place that answers.
	PlaceOnline = "online"
	// PlaceOffline is a computer that is off or whose AgentBox isn't running,
	// or a hub or pool that doesn't answer; Error says more.
	PlaceOffline = "offline"
	// PlaceApproval is a Connect computer that waits for this one to be
	// approved there (ApprovalCode).
	PlaceApproval = "approval"
	// PlaceGone is one a profile or a project still names, but that isn't
	// connected any more.
	PlaceGone = "gone"
)

// Places is GET /v1/places: every place, this computer first, then the other
// computers by name, then the hubs with their pools.
type Places struct {
	Places []Place `json:"places"`
	// Errors are what couldn't be listed (AgentBox Connect or a hub that
	// didn't answer), a sentence each; the rest is listed all the same.
	Errors []string `json:"errors"`
}

// Place is one place: a computer, or a hub with its pools. A hub isn't itself
// somewhere agents run, so it is never chosen: its pools are.
type Place struct {
	// ID is what settings and requests name it by; a hub's is "hub:<host>",
	// which only tells it apart.
	ID   string `json:"id"`
	Kind string `json:"kind"` // PlaceKindComputer or PlaceKindHub
	Name string `json:"name"`
	// Self says it is this computer.
	Self bool `json:"self,omitempty"`
	// From is how another computer is reached: "connect" or "hub", as
	// Machine.From.
	From     string `json:"from,omitempty"`
	Hostname string `json:"hostname,omitempty"`
	// Version is the AgentBox it runs, when known.
	Version string `json:"version,omitempty"`
	// URL is a hub's address.
	URL   string `json:"url,omitempty"`
	State string `json:"state"` // PlaceOnline, PlaceOffline, PlaceApproval or PlaceGone
	// Error is why it isn't online, or what couldn't be asked of it.
	Error string `json:"error,omitempty"`
	// ApprovalCode is what to approve on a computer in state PlaceApproval.
	ApprovalCode string `json:"approvalCode,omitempty"`
	// LastSeenAt is when another computer was last connected, when known.
	LastSeenAt time.Time `json:"lastSeenAt,omitzero,omitempty"`
	// Load is how busy a computer is; absent when it isn't known (it is off,
	// or runs an older AgentBox). A hub's is its pools'.
	Load *PlaceLoad `json:"load,omitempty"`
	// Profiles are the profiles whose projects may use it. A hub's is empty:
	// see its pools.
	Profiles []PlaceProfile `json:"profiles"`
	// Projects are the projects that override their profile's places and may
	// use it.
	Projects []PlaceProject `json:"projects"`
	// CanOpen says its AgentBox can be opened in the app now: a computer that
	// is online. For a Connect computer that is POST
	// /v1/connect/machines/{id}/open, the id being what follows
	// "machine:connect:". A hub's says its page can be opened at URL.
	CanOpen bool `json:"canOpen"`
	// AccountHub is a hub's ID on the AgentBox Connect account this computer
	// is signed in to, for one that is on it (ConnectHub.ID), and
	// AccountName its name there.
	AccountHub  string `json:"accountHub,omitempty"`
	AccountName string `json:"accountName,omitempty"`
	// Pools are a hub's connected pools; empty for a computer.
	Pools []PlacePool `json:"pools"`
}

// PlacePool is one pool of a hub, a place of its own.
type PlacePool struct {
	ID   string `json:"id"` // "pool:<name>"
	Name string `json:"name"`
	// HubPool is the hub's pool its agents go to, "" for the hub's default
	// (Pool.HubPool).
	HubPool string `json:"hubPool,omitempty"`
	State   string `json:"state"` // PlaceOnline, PlaceOffline or PlaceGone
	Error   string `json:"error,omitempty"`
	// Load is its runners now; absent when the hub didn't say.
	Load *PlaceLoad `json:"load,omitempty"`
	// Info is what its machines are, as Pool.Info.
	Info     *HubPoolInfo   `json:"info,omitempty"`
	Profiles []PlaceProfile `json:"profiles"`
	Projects []PlaceProject `json:"projects"`
	// FromAccount says it came with a hub on the account, not by hand: it
	// goes when the hub does.
	FromAccount bool `json:"fromAccount,omitempty"`
}

// PlaceLoad is how busy a place is now.
type PlaceLoad struct {
	// Running and Queued count agents.
	Running int `json:"running"`
	Queued  int `json:"queued"`
	// Max is the most it runs at once, 0 when it has no such limit.
	Max int `json:"max,omitempty"`
	// MemoryTotal and MemoryAvailable are a computer's (its VM's), in bytes;
	// 0 when unknown.
	MemoryTotal     int64 `json:"memoryTotal,omitempty"`
	MemoryAvailable int64 `json:"memoryAvailable,omitempty"`
}

// PlaceProfile is a profile whose projects may use a place, and whether their
// new agents go there by default.
type PlaceProfile struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Default bool   `json:"default"`
}

// PlaceProject is a project that chooses places itself.
type PlaceProject struct {
	Name    string `json:"name"` // its slug
	Default bool   `json:"default"`
}

// ProfilePlaces is where a profile's projects may run their agents
// (AccountProfile.Places).
type ProfilePlaces struct {
	// AllComputers allows this computer and every other one, those added
	// later included, and AccountPools. No other pool is part of it.
	AllComputers bool `json:"allComputers"`
	// Allowed are the ids of the places allowed one by one: every pool, and
	// the computers when AllComputers is off.
	Allowed []string `json:"allowed"`
	// Default is the id of the place new agents go to; always an allowed one.
	Default string `json:"default"`
	// AccountPools are the ids of the pools of the hubs on the user's own
	// AgentBox Connect account, which AllComputers allows too.
	AccountPools []string `json:"accountPools,omitempty"`
}

// ProjectPlaces is where a project's agents may run (Project.Places): its
// profile's places, with what it overrides.
type ProjectPlaces struct {
	AllComputers bool     `json:"allComputers"`
	Allowed      []string `json:"allowed"`
	Default      string   `json:"default"`
	// OwnAllowed says the project chooses which places are allowed
	// (AllComputers and Allowed), and OwnDefault its default place, instead
	// of following its profile.
	OwnAllowed bool `json:"ownAllowed"`
	OwnDefault bool `json:"ownDefault"`
	// Problem is why the default can't be used now: a default of its own that
	// its places no longer allow. An agent that names no place is made on this
	// computer meanwhile, or refused when that isn't allowed either.
	Problem string `json:"problem,omitempty"`
	// AccountPools is ProfilePlaces.AccountPools.
	AccountPools []string `json:"accountPools,omitempty"`
}

// Allows reports whether the project's agents may run on the place id.
func (p ProjectPlaces) Allows(id string) bool {
	return p.AllComputers && (!strings.HasPrefix(id, PlacePoolPrefix) || slices.Contains(p.AccountPools, id)) || slices.Contains(p.Allowed, id)
}

// UpdateProfilePlaces changes a profile's places
// (UpdateAccountProfileRequest.Places); a part left out stays as it is. A
// default that would be left out of what is allowed is refused.
type UpdateProfilePlaces struct {
	AllComputers *bool     `json:"allComputers,omitempty"`
	Allowed      *[]string `json:"allowed,omitempty"`
	Default      *string   `json:"default,omitempty"`
}

// UpdateProjectPlaces changes a project's places
// (UpdateProjectRequest.Places). Setting AllComputers or Allowed starts
// overriding which places are allowed, from what the project had, and
// Default its default place; OwnAllowed or OwnDefault false follows the
// profile again.
type UpdateProjectPlaces struct {
	AllComputers *bool     `json:"allComputers,omitempty"`
	Allowed      *[]string `json:"allowed,omitempty"`
	Default      *string   `json:"default,omitempty"`
	OwnAllowed   *bool     `json:"ownAllowed,omitempty"`
	OwnDefault   *bool     `json:"ownDefault,omitempty"`
}

// Places lists every place agents can run, with which profiles use it.
func (c *Client) Places(ctx context.Context) (Places, error) {
	var out Places
	return out, c.do(ctx, http.MethodGet, "/v1/places", nil, &out)
}
