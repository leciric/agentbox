// Package pool is the daemon's side of a hub's agent pool: the pools this
// machine may place agents on, the hub's placement API, the runner's API
// through the hub, and Runtime, the agentrt.Runtime of machines that are
// runner pods.
package pool

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"agentbox/hubapi"
	"agentbox/internal/naming"
)

// Placement is where an agent's machine runs: Local (this machine's Incus) or
// a pool, "pool:<name>".
const (
	Local      = "local"
	PoolPrefix = "pool:"
)

// ParsePlacement checks a placement and says which pool it names, if any; ""
// is Local.
func ParsePlacement(placement string) (pool string, err error) {
	switch {
	case placement == "" || placement == Local:
		return "", nil
	case strings.HasPrefix(placement, PoolPrefix):
		name := strings.TrimPrefix(placement, PoolPrefix)
		if err := ValidName(name); err != nil {
			return "", err
		}
		return name, nil
	}
	return "", fmt.Errorf("%q isn't a placement: use local, or pool:<name> for a pool you connected (agentbox pool list)", placement)
}

// ValidName checks a pool's name: lowercase letters, digits and dashes.
func ValidName(name string) error { return naming.Validate("pool", name, 40) }

// Config is one pool this machine may place agents on: a hub, the pool
// token its admin gave the user, and which of the hub's pools it places on.
type Config struct {
	Name  string `json:"name"`
	Hub   string `json:"hub"`
	Token string `json:"token"`
	// HubPool is the hub's pool its agents go to (hubapi.PathPoolPools);
	// "" is the hub's default pool, which a hub older than named pools
	// serves as its only one.
	HubPool string `json:"hubPool,omitempty"`
}

// HubPoolName is the hub pool c places on, by name: never "".
func (c Config) HubPoolName() string {
	if c.HubPool == "" {
		return hubapi.PoolDefault
	}
	return c.HubPool
}

// Check checks a pool before it is saved, normalising its hub's URL.
func (c *Config) Check() error {
	if err := ValidName(c.Name); err != nil {
		return err
	}
	c.Hub = strings.TrimRight(strings.TrimSpace(c.Hub), "/")
	if u, err := url.Parse(c.Hub); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return fmt.Errorf("%q isn't a hub URL: use https://hub.example.com", c.Hub)
	}
	c.Token = strings.TrimSpace(c.Token)
	if !strings.HasPrefix(c.Token, hubapi.PoolTokenPrefix) {
		return errors.New("that isn't a pool token: the hub's admin generates one for you (abx_k_…)")
	}
	if c.HubPool = strings.TrimSpace(c.HubPool); c.HubPool == hubapi.PoolDefault {
		c.HubPool = ""
	}
	if c.HubPool != "" {
		if err := naming.Validate("hub pool", c.HubPool, 40); err != nil {
			return err
		}
	}
	return nil
}

// File is where a daemon keeps its pools, in its configuration directory. It
// holds their tokens, so only its owner may read it.
func File(configDir string) string { return filepath.Join(configDir, "pools.json") }

// Load reads the pools saved in path, by name; none when there is no file.
func Load(path string) ([]Config, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var pools []Config
	if err := json.Unmarshal(data, &pools); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	slices.SortFunc(pools, func(a, b Config) int { return strings.Compare(a.Name, b.Name) })
	return pools, nil
}

// Find is the pool named name in path.
func Find(path, name string) (Config, error) {
	pools, err := Load(path)
	if err != nil {
		return Config{}, err
	}
	for _, p := range pools {
		if p.Name == name {
			return p, nil
		}
	}
	return Config{}, fmt.Errorf("there is no pool %q: connect it with agentbox pool connect %s <hub URL>", name, name)
}

// Save adds c to the pools in path, replacing one of the same name.
func Save(path string, c Config) error {
	if err := c.Check(); err != nil {
		return err
	}
	pools, err := Load(path)
	if err != nil {
		return err
	}
	pools = slices.DeleteFunc(pools, func(p Config) bool { return p.Name == c.Name })
	return write(path, append(pools, c))
}

// Remove forgets the pool named name, reporting whether there was one.
func Remove(path, name string) (bool, error) {
	pools, err := Load(path)
	if err != nil {
		return false, err
	}
	n := len(pools)
	pools = slices.DeleteFunc(pools, func(p Config) bool { return p.Name == name })
	if len(pools) == n {
		return false, nil
	}
	return true, write(path, pools)
}

func write(path string, pools []Config) error {
	slices.SortFunc(pools, func(a, b Config) int { return strings.Compare(a.Name, b.Name) })
	data, err := json.MarshalIndent(pools, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// NotAllowed is the error for placing project's agents on a pool that
// doesn't serve it: a pool serves only the projects that chose it as their
// placement (or were given it before that rule, agentbox pool projects).
func NotAllowed(pool, project string) error {
	return fmt.Errorf("pool %s doesn't serve project %s: agents go only to a pool the project chose as its placement, in the project's settings or with agentbox project placement %s pool:%s", pool, project, project, pool)
}
