package hub

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"agentbox/hubapi"
)

// A hub serves one or more named pools (hubapi.PathPoolPools), each a queue
// of its own that its own runners claim from and its own ScaledJob scales on
// (PathPoolPending?pool=<name>). A hub given none serves one, called
// hubapi.PoolDefault, as every hub did before pools had names. A placement or
// a claim that names no pool is for the hub's default pool: the one its admin
// marked "default", else the first listed. So a daemon or a runner older than
// named pools keeps working against a newer hub, whatever its pools are
// called. hubPool is the one place a missing name is resolved: below it, the
// store and the views take a pool's name as given.

// HubPool is one pool a hub serves, as its admin configured it
// (AGENTBOX_HUB_POOLS): its name, what its machines are, and what its nodes
// cost, when the admin priced them.
type HubPool struct {
	Name string
	// Default marks the pool a placement or a claim that names none goes
	// to; ParsePools and Server.pools leave exactly one marked.
	Default bool
	hubapi.PoolDescriptor
	Cost *NodeCost
}

// hubPoolJSON is a HubPool in AGENTBOX_HUB_POOLS.
type hubPoolJSON struct {
	Name        string          `json:"name"`
	Default     bool            `json:"default"`
	Description string          `json:"description"`
	Arch        string          `json:"arch"`
	Isolation   string          `json:"isolation"`
	Spot        bool            `json:"spot"`
	NodeSize    string          `json:"nodeSize"`
	MaxRunners  int             `json:"maxRunners"`
	Encrypted   bool            `json:"encrypted"`
	Cost        json.RawMessage `json:"cost"`
}

var poolNameRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,38}[a-z0-9])?$`)

// ParsePools reads a hub's pools from their JSON: a list of
// {name, default, description, arch, isolation, spot, nodeSize, maxRunners,
// encrypted, cost}, where only name is needed, encrypted says its runners have
// a runner key (hubapi.PoolDescriptor.Encrypted), and cost is a NodeCost. At most one is
// "default": true; with none marked, the first is the default.
func ParsePools(s string) ([]HubPool, error) {
	var in []hubPoolJSON
	d := json.NewDecoder(strings.NewReader(s))
	d.DisallowUnknownFields()
	if err := d.Decode(&in); err != nil {
		return nil, fmt.Errorf("the hub's pools: %w", err)
	}
	if len(in) == 0 {
		return nil, errors.New("the hub's pools: the list is empty: give at least one, or none at all for the one pool called " + hubapi.PoolDefault)
	}
	seen := map[string]bool{}
	out := make([]HubPool, 0, len(in))
	for _, p := range in {
		switch {
		case !poolNameRE.MatchString(p.Name):
			return nil, fmt.Errorf("the hub's pools: %q isn't a pool name: lowercase letters, digits and dashes, at most 40", p.Name)
		case seen[p.Name]:
			return nil, fmt.Errorf("the hub's pools: %s is there twice", p.Name)
		case p.Default && slices.ContainsFunc(out, func(o HubPool) bool { return o.Default }):
			return nil, fmt.Errorf("the hub's pools: %s and another are both marked default: mark one", p.Name)
		case p.Arch != "" && p.Arch != "amd64" && p.Arch != "arm64":
			return nil, fmt.Errorf("the hub's pools: %s: arch is %q: amd64 or arm64", p.Name, p.Arch)
		case p.Isolation != "" && p.Isolation != hubapi.PoolIsolationRunc && p.Isolation != hubapi.PoolIsolationKata:
			return nil, fmt.Errorf("the hub's pools: %s: isolation is %q: runc or kata", p.Name, p.Isolation)
		case p.MaxRunners < 0:
			return nil, fmt.Errorf("the hub's pools: %s: maxRunners is %d, a number of runner pods", p.Name, p.MaxRunners)
		case len(p.Description) > 500 || len(p.NodeSize) > 100:
			return nil, fmt.Errorf("the hub's pools: %s: its description or node size is too long", p.Name)
		}
		seen[p.Name] = true
		hp := HubPool{Name: p.Name, Default: p.Default, PoolDescriptor: hubapi.PoolDescriptor{
			Description: p.Description, Arch: p.Arch, Isolation: p.Isolation, Spot: p.Spot, NodeSize: p.NodeSize, MaxRunners: p.MaxRunners, Encrypted: p.Encrypted,
		}}
		if c := bytes.TrimSpace(p.Cost); len(c) > 0 && !bytes.Equal(c, []byte("null")) {
			cost, err := ParseNodeCost(c)
			if err != nil {
				return nil, fmt.Errorf("the hub's pools: %s: its cost: %w", p.Name, err)
			}
			if hp.NodeSize == "" {
				hp.NodeSize = cost.NodeSize
			}
			hp.Cost = cost
		}
		out = append(out, hp)
	}
	if !slices.ContainsFunc(out, func(p HubPool) bool { return p.Default }) {
		out[0].Default = true
	}
	return out, nil
}

// pools are the pools this hub serves: Pools, or the one called
// hubapi.PoolDefault; exactly one is marked Default (the first, when Pools
// came with none marked). The default pool takes PoolMax and PoolCost's
// nodes when it wasn't given its own, as the one pool did before pools had
// names.
func (s *Server) pools() []HubPool {
	pools := s.Pools
	if len(pools) == 0 {
		pools = []HubPool{{Name: hubapi.PoolDefault}}
	}
	def := max(slices.IndexFunc(pools, func(p HubPool) bool { return p.Default }), 0)
	out := make([]HubPool, len(pools))
	for i, p := range pools {
		p.Default = i == def
		if p.Default {
			if p.MaxRunners == 0 {
				p.MaxRunners = s.PoolMax
			}
			if p.Cost == nil {
				p.Cost = s.PoolCost.Nodes()
			}
			if p.NodeSize == "" && p.Cost != nil {
				p.NodeSize = p.Cost.NodeSize
			}
		}
		out[i] = p
	}
	return out
}

// hubPool is the pool a placement, a claim or a KEDA reading names, and the
// one place a missing name is resolved: "" is the default pool. One this hub
// doesn't serve is a 400 that names those it does.
func (s *Server) hubPool(name string) (HubPool, error) {
	pools := s.pools()
	names := make([]string, len(pools))
	for i, p := range pools {
		if p.Name == name || name == "" && p.Default {
			return p, nil
		}
		names[i] = p.Name
	}
	return HubPool{}, httpError{http.StatusBadRequest, fmt.Sprintf("this hub has no pool %q: it serves %s", maxLen(name, 60), strings.Join(names, ", "))}
}

// EncryptPool marks the pool named ("" is the default one) as encrypted end to
// end (hubapi.PoolDescriptor.Encrypted), its runners having a runner key.
// Before the hub serves.
func (s *Server) EncryptPool(name string) {
	if len(s.Pools) == 0 {
		s.Pools = []HubPool{{Name: hubapi.PoolDefault}}
	}
	for i, p := range s.Pools {
		if s.SamePool(p.Name, name) {
			s.Pools[i].Encrypted = true
		}
	}
}

// SamePool is whether two names are the same pool's, "" being the default one.
func (s *Server) SamePool(a, b string) bool {
	x, xerr := s.hubPool(a)
	y, yerr := s.hubPool(b)
	return xerr == nil && yerr == nil && x.Name == y.Name
}

// moveLegacyQueue moves what waits in the queue called hubapi.PoolDefault
// to the default pool when this hub doesn't serve one by that name: a hub
// upgraded from one pool to several keeps, under that name, the placements
// queued before (an older hub's schema has every placement there), which no
// runner would claim otherwise.
func (s *Server) moveLegacyQueue(ctx context.Context) {
	def, err := s.hubPool("")
	if err != nil || slices.ContainsFunc(s.pools(), func(p HubPool) bool { return p.Name == hubapi.PoolDefault }) {
		return
	}
	if n, err := s.Store.MoveQueued(ctx, hubapi.PoolDefault, def.Name); err != nil {
		s.logf("moving the placements queued before the hub had named pools: %v", err)
	} else if n > 0 {
		s.logf("moved %d placements queued before the hub had named pools to its default pool, %s", n, def.Name)
		s.wakeClaims()
	}
}

// listPools answers hubapi.PathPoolPools: the pools, to a daemon with a pool
// token.
func (s *Server) listPools(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.poolCredential(r, hubapi.PoolTokenUser); err != nil {
		return err
	}
	s.poolUpkeep(r.Context())
	pools := s.pools()
	out := make([]hubapi.PoolInfo, len(pools))
	for i, p := range pools {
		now := time.Now()
		c, err := s.Store.PoolCounts(r.Context(), p.Name, now, now)
		if err != nil {
			return err
		}
		out[i] = hubapi.PoolInfo{Name: p.Name, Default: p.Default, PoolDescriptor: p.PoolDescriptor, Running: c.Claimed, Queued: c.Queued}
	}
	return writeJSON(w, http.StatusOK, out)
}

// poolMax is the most runner pods the pools run at once, added up: 0 when
// any pool's isn't known.
func (s *Server) poolMax() int {
	n := 0
	for _, p := range s.pools() {
		if p.MaxRunners <= 0 {
			return 0
		}
		n += p.MaxRunners
	}
	return n
}

// poolMaxNodes is the most runner nodes of the priced pools, added up.
func (s *Server) poolMaxNodes() int {
	n := 0
	for _, p := range s.pools() {
		if p.Cost != nil {
			n += p.Cost.MaxNodes
		}
	}
	return n
}
