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
	"sync"

	"agentbox/hubapi"
	"agentbox/internal/naming"
	"agentbox/internal/poolkey"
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
	// "" is whichever the hub marks its default (hubapi.PoolInfo.Default),
	// which a hub older than named pools serves as its only one. A name,
	// hubapi.PoolDefault included, is that pool only.
	HubPool string `json:"hubPool,omitempty"`
	// Key is the pool's connect key (poolkey.ConnectKey), which pins its
	// machines': with one, everything between this machine and the pool's
	// runners is encrypted end to end, and nothing goes in the clear. ""
	// reaches them in the clear, as far as the hub is concerned.
	Key string `json:"key,omitempty"`
	// SessionSecret is what this machine's agents' sessions kept on the hub
	// are encrypted with (SessionKey). It never leaves this machine.
	SessionSecret []byte `json:"sessionSecret,omitempty"`
	// Account is the hub's ID on the AgentBox Connect account this machine is
	// signed in to, for a pool that came with the account
	// (internal/daemon/accounthubs.go); "" for one connected by hand. The
	// daemon keeps these in step with the account.
	Account string `json:"account,omitempty"`
	// Gone is one whose hub left the account while agents were on it: it stays
	// for them, and takes no new one.
	Gone bool `json:"gone,omitempty"`
	// NeedsKey is one whose hub says it is encrypted, and that this machine has
	// no connect key for: no agent can go there until it does.
	NeedsKey bool `json:"needsKey,omitempty"`
}

// ErrNeedsKey is an encrypted pool of the account's this machine has no
// connect key for.
var ErrNeedsKey = errors.New("it is encrypted end to end, and this computer hasn't got its connect key (abx_ck_…): get one from whoever runs the pool, and give it here")

// Usable is why no new agent can go to the pool, as far as this machine knows
// without asking its hub; nil when one can.
func (c Config) Usable() error {
	switch {
	case c.Gone:
		return fmt.Errorf("the pool %s can't be used any more: its hub is no longer on your AgentBox Connect account", c.Name)
	case c.NeedsKey && c.Key == "":
		return fmt.Errorf("the pool %s: %w, in Settings → Places or with agentbox pool key use %s", c.Name, ErrNeedsKey, c.Name)
	}
	return nil
}

// SameHub reports whether two hub addresses are the same hub's.
func SameHub(a, b string) bool { return hubKey(a) == hubKey(b) }

func hubKey(raw string) string {
	u, err := url.Parse(strings.TrimRight(strings.TrimSpace(raw), "/"))
	if err != nil || u.Host == "" {
		return raw
	}
	scheme, host := strings.ToLower(u.Scheme), strings.ToLower(u.Host)
	if port := u.Port(); scheme == "https" && port == "443" || scheme == "http" && port == "80" {
		host = strings.TrimSuffix(host, ":"+port)
	}
	return scheme + "://" + host + strings.TrimRight(u.Path, "/")
}

// Encrypted reports whether the pool is encrypted end to end.
func (c Config) Encrypted() bool { return c.Key != "" }

// ErrWouldDecrypt is Save refusing to turn an encrypted pool into one in the
// clear.
var ErrWouldDecrypt = errors.New("the pool is encrypted")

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
	if c.HubPool = strings.TrimSpace(c.HubPool); c.HubPool != "" {
		if err := naming.Validate("hub pool", c.HubPool, 40); err != nil {
			return err
		}
	}
	if c.Key = strings.TrimSpace(c.Key); c.Key != "" {
		if _, err := poolkey.ParseConnectKey(c.Key); err != nil {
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

// fileMu keeps two changes to the pools' file from losing one of them.
var fileMu sync.Mutex

// Save adds c to the pools in path, replacing one of the same name, whose
// session secret it keeps. An encrypted one isn't replaced by one in the clear
// (ErrWouldDecrypt): that takes forgetting it first.
func Save(path string, c Config) error { return save(path, c, false) }

// SaveInTheClear is Save for a pool somebody said outright isn't encrypted any
// more: it replaces an encrypted one too, forgetting its key.
func SaveInTheClear(path string, c Config) error {
	c.Key = ""
	return save(path, c, true)
}

func save(path string, c Config, decrypt bool) error {
	if err := c.Check(); err != nil {
		return err
	}
	fileMu.Lock()
	defer fileMu.Unlock()
	pools, err := Load(path)
	if err != nil {
		return err
	}
	for _, p := range pools {
		if p.Name != c.Name {
			continue
		}
		if p.Encrypted() && !c.Encrypted() && !decrypt {
			return fmt.Errorf("%w: give its connect key (abx_ck_…) to connect %s again, or disconnect it first to use it without encryption", ErrWouldDecrypt, c.Name)
		}
		if len(c.SessionSecret) == 0 {
			c.SessionSecret = p.SessionSecret
		}
	}
	pools = slices.DeleteFunc(pools, func(p Config) bool { return p.Name == c.Name })
	return write(path, append(pools, c))
}

// Remove forgets the pool named name, reporting whether there was one.
func Remove(path, name string) (bool, error) {
	fileMu.Lock()
	defer fileMu.Unlock()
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

// Update changes the pools in path as change says, all at once. One it adds or
// changes is checked as Save checks it.
func Update(path string, change func([]Config) ([]Config, error)) error {
	fileMu.Lock()
	defer fileMu.Unlock()
	pools, err := Load(path)
	if err != nil {
		return err
	}
	before, _ := json.Marshal(pools)
	if pools, err = change(pools); err != nil {
		return err
	}
	for i := range pools {
		if err := pools[i].Check(); err != nil {
			return fmt.Errorf("the pool %s: %w", pools[i].Name, err)
		}
	}
	if after, _ := json.Marshal(pools); string(after) == string(before) {
		return nil
	}
	return write(path, pools)
}

// SetKey gives the pool named name the connect key, or with "" takes away the
// one it has.
func SetKey(path, name, key string) error {
	return Update(path, func(pools []Config) ([]Config, error) {
		i := slices.IndexFunc(pools, func(p Config) bool { return p.Name == name })
		if i < 0 {
			return nil, fmt.Errorf("there is no pool %q", name)
		}
		pools[i].Key = strings.TrimSpace(key)
		return pools, nil
	})
}

// SessionKey is the key the sessions of the agent on branch of repo are
// encrypted with before the pool name's hub keeps them, the same for each of
// the agent's runners. It makes this machine's secret for the pool the first
// time. Forgetting the pool forgets the secret, and with it whatever the hub
// still keeps.
func SessionKey(path, name, repo, branch string) ([]byte, error) {
	fileMu.Lock()
	defer fileMu.Unlock()
	pools, err := Load(path)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(pools, func(p Config) bool { return p.Name == name })
	if i < 0 {
		return nil, fmt.Errorf("there is no pool %q", name)
	}
	if len(pools[i].SessionSecret) == 0 {
		if pools[i].SessionSecret, err = poolkey.NewSecret(); err != nil {
			return nil, err
		}
		if err := write(path, pools); err != nil {
			return nil, err
		}
	}
	return poolkey.SessionKey(pools[i].SessionSecret, repo, branch)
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
