// Package secrets holds the API keys and tokens you hand to agents.
//
// A secret is a name, validated like an environment variable, and a value,
// global (every agent of every project gets it), at project scope (every agent
// of the project gets it) or for one agent. A project's secret can also be
// shared with other projects, as a link to it (state.SecretShare). The narrower
// scope wins a name they share: agent > project > shared > global. Values
// are sealed with AES-256-GCM under a key in ~/.config/agentbox/secrets.key
// before they reach SQLite, and are opened in one direction only: into the
// agent they belong to, as a file inside its machine.
//
// What the encryption is for, stated plainly: it protects a *copied* state.db —
// a backup, a synced directory, a disk someone else reads — not a compromised
// user account. The key sits next to the database, readable by the same user,
// and the Claude Code and GitHub tokens in ~/.config/agentbox/credentials are
// already plain 0600 files. Anyone who can read your home directory can read
// your secrets. See D52.
package secrets

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"agentbox/internal/redact"
	"agentbox/internal/state"
)

// MaxNameLen keeps names readable in lists; MaxValueLen is a sanity bound, well
// above any real key, so a misdirected file upload fails here rather than
// landing in every agent's shell environment.
const (
	MaxNameLen  = 64
	MaxValueLen = 64 << 10
)

// envName is an environment variable name: what a shell can export and an AI
// tool can read as $NAME.
var envName = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)

// reserved are the variables AgentBox writes into every agent itself
// (agentEnv in internal/agent). A secret of the same name would be sourced
// after them and quietly replace a login, so it is refused with the command
// that really changes that thing.
var reserved = map[string]string{
	"CLAUDE_CODE_OAUTH_TOKEN": "the Claude Code login: agentbox claude-account <project|project/agent> <account>",
	"GH_TOKEN":                "the GitHub login: agentbox github-account <project|project/agent> <account>",
	"GITHUB_TOKEN":            "the GitHub login: agentbox github-account <project|project/agent> <account>",
	"COMPOSE_PROJECT_NAME":    "the Compose project every agent of a project shares",
}

// ValidateName checks a secret's name: an environment variable name, so that
// what the list says is exactly what the agent reads.
func ValidateName(n string) error {
	switch {
	case n == "":
		return errors.New("a secret needs a name, like OPENAI_API_KEY")
	case len(n) > MaxNameLen:
		return fmt.Errorf("the name %q is longer than %d characters", n, MaxNameLen)
	case !envName.MatchString(n):
		return fmt.Errorf("invalid secret name %q: use an environment variable name — capital letters, digits and underscores, not starting with a digit (like OPENAI_API_KEY)", n)
	}
	if why, ok := reserved[n]; ok {
		return fmt.Errorf("%s is written into every agent by AgentBox: change it where it comes from, %s", n, why)
	}
	return nil
}

// Secret is a stored secret without its value. It is what every list, event
// and log sees: the name, where it lives, and how old the value is.
type Secret struct {
	Project   string // state.GlobalProject for a global secret
	Agent     string // empty for a project or global secret
	Name      string
	UpdatedAt time.Time
	Delivery  Delivery
	// LeadManaged is a project secret the project's lead keeps fresh and may
	// fulfil agents' requests for (state.Secret.LeadManaged).
	LeadManaged bool
	// SharedInto is the project that gets it through a share, for a secret of
	// another project (state.Secret.SharedInto).
	SharedInto string
}

// Scope is state.ScopeGlobal, state.ScopeShared, state.ScopeProject or
// state.ScopeAgent.
func (s Secret) Scope() string {
	if s.SharedInto != "" {
		return state.ScopeShared
	}
	if s.Project == state.GlobalProject {
		return state.ScopeGlobal
	}
	if s.Agent == "" {
		return state.ScopeProject
	}
	return state.ScopeAgent
}

// Value is a secret on its way into an agent: the only place a plaintext value
// goes.
type Value struct {
	Name     string
	Value    string
	Delivery Delivery
}

// Store is the secrets of every project, in the daemon's state, sealed under
// the key at KeyPath.
type Store struct {
	State   *state.Store
	KeyPath string // ~/.config/agentbox/secrets.key
}

// ready reports the programming error of a store built without state: the
// daemon builds the one real Store (server.go), and a Manager that reached
// here without one would otherwise deliver silently empty files.
func (s Store) ready() error {
	if s.State == nil {
		return errors.New("no secrets store: this AgentBox was built without one, which is a bug")
	}
	return nil
}

// Set stores a value under a name, replacing whatever was there. An empty agent
// is a project secret; project state.GlobalProject is a global one, and an
// empty project an AgentBox-wide connector's token. It returns the stored
// secret, which carries no value.
func (s Store) Set(ctx context.Context, project, agent, secretName, value string) (Secret, error) {
	if err := s.ready(); err != nil {
		return Secret{}, err
	}
	if (project == "" || project == state.GlobalProject) && agent != "" {
		return Secret{}, errors.New("an agent's secret needs its project")
	}
	if err := ValidateName(secretName); err != nil {
		return Secret{}, err
	}
	if err := validateValue(secretName, value); err != nil {
		return Secret{}, err
	}
	sealed, err := s.seal(value)
	if err != nil {
		return Secret{}, err
	}
	// A new secret of a name we know is mapped to its service's host; one
	// that exists keeps the delivery the user gave it (state.SetSecret).
	d := Suggest(secretName)
	if prev, err := s.State.Secret(ctx, project, agent, secretName); err == nil {
		d = prev.Delivery
	} else if !errors.Is(err, state.ErrNotFound) {
		return Secret{}, err
	}
	if err := checkHeaderValue(secretName, value, d); err != nil {
		return Secret{}, err
	}
	stored := state.Secret{Project: project, Agent: agent, Name: secretName, Value: sealed, UpdatedAt: time.Now().Truncate(time.Second), Delivery: d}
	if err := s.State.SetSecret(ctx, stored); err != nil {
		return Secret{}, err
	}
	redact.Learn([]redact.Known{{Name: secretName, Value: value}})
	return without([]state.Secret{stored})[0], nil
}

// SetDelivery changes how a stored secret reaches its agents. The daemon
// writes the agents' files again right after.
func (s Store) SetDelivery(ctx context.Context, project, agent, secretName string, d Delivery) (Secret, error) {
	if err := s.ready(); err != nil {
		return Secret{}, err
	}
	stored, d, err := s.checkDelivery(ctx, project, agent, secretName, d)
	if err != nil {
		return Secret{}, err
	}
	if err := s.State.SetSecretDelivery(ctx, project, agent, secretName, d); err != nil {
		return Secret{}, err
	}
	stored.Delivery = d
	return without([]state.Secret{stored})[0], nil
}

// CheckDelivery is what SetDelivery would store, or why it would refuse to,
// with nothing changed: what the user is asked to approve can be saved.
func (s Store) CheckDelivery(ctx context.Context, project, agent, secretName string, d Delivery) (Delivery, error) {
	if err := s.ready(); err != nil {
		return Delivery{}, err
	}
	_, d, err := s.checkDelivery(ctx, project, agent, secretName, d)
	return d, err
}

func (s Store) checkDelivery(ctx context.Context, project, agent, secretName string, d Delivery) (state.Secret, Delivery, error) {
	d = Normalize(d)
	if err := ValidateDelivery(d); err != nil {
		return state.Secret{}, d, err
	}
	stored, err := s.State.Secret(ctx, project, agent, secretName)
	if err != nil {
		return state.Secret{}, d, err
	}
	if !envName.MatchString(stored.Name) {
		return state.Secret{}, d, fmt.Errorf("secret %s: %w", secretName, state.ErrNotFound)
	}
	if d.Host != "" {
		value, err := s.open(stored.Value)
		if err != nil {
			return state.Secret{}, d, err
		}
		if err := checkHeaderValue(secretName, value, d); err != nil {
			return state.Secret{}, d, err
		}
	}
	return stored, d, nil
}

// SetSetting keeps a secret of AgentBox's own, not of any project's agents —
// the phone tunnel's token, say — sealed like the others, in the daemon's
// setting of that name. An empty value removes it.
func (s Store) SetSetting(ctx context.Context, setting, value string) error {
	if err := s.ready(); err != nil {
		return err
	}
	if value == "" {
		return s.State.SetSetting(ctx, setting, "")
	}
	if err := validateValue(setting, value); err != nil {
		return err
	}
	sealed, err := s.seal(value)
	if err != nil {
		return err
	}
	return s.State.SetSetting(ctx, setting, base64.StdEncoding.EncodeToString(sealed))
}

// Setting opens what SetSetting kept: "" when there's nothing.
func (s Store) Setting(ctx context.Context, setting string) (string, error) {
	if err := s.ready(); err != nil {
		return "", err
	}
	v, err := s.State.Setting(ctx, setting)
	if err != nil || v == "" {
		return "", err
	}
	sealed, err := base64.StdEncoding.DecodeString(v)
	if err != nil {
		return "", fmt.Errorf("the stored %s isn't a sealed secret: set it again", setting)
	}
	return s.open(sealed)
}

// validateValue refuses what could never become an environment variable, and
// says which secret it was about: the value itself must never be echoed back.
func validateValue(secretName, value string) error {
	switch {
	case value == "":
		return fmt.Errorf("%s has no value: pipe one in, or remove the secret", secretName)
	case len(value) > MaxValueLen:
		return fmt.Errorf("the value of %s is %d bytes, more than the %d a secret may hold: it is a key or a token, not a file", secretName, len(value), MaxValueLen)
	case strings.ContainsRune(value, 0):
		return fmt.Errorf("the value of %s contains a NUL byte, which no environment variable can hold", secretName)
	}
	return nil
}

// SetLeadManaged lets the project's lead answer agents' requests for one of
// the project's own secrets, or stops it.
func (s Store) SetLeadManaged(ctx context.Context, project, secretName string, managed bool) error {
	if err := s.ready(); err != nil {
		return err
	}
	return s.State.SetSecretLeadManaged(ctx, project, secretName, managed)
}

// Remove forgets one secret. Running agents lose it the next time their file is
// written, which is what the daemon does right after this.
func (s Store) Remove(ctx context.Context, project, agent, secretName string) error {
	if err := s.ready(); err != nil {
		return err
	}
	return s.State.RemoveSecret(ctx, project, agent, secretName)
}

// List is one scope's secrets, by name: the global ones for project
// state.GlobalProject, a project's own when agent is "", otherwise that
// agent's own.
func (s Store) List(ctx context.Context, project, agent string) ([]Secret, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	stored, err := s.State.Secrets(ctx, project, agent)
	if err != nil {
		return nil, err
	}
	return without(stored), nil
}

// Project is every secret of a project, both scopes, project ones first.
func (s Store) Project(ctx context.Context, project string) ([]Secret, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	stored, err := s.State.ProjectSecrets(ctx, project)
	if err != nil {
		return nil, err
	}
	return without(stored), nil
}

// without drops the ciphertext, which is where the boundary is: everything
// above this package works on names.
func without(stored []state.Secret) []Secret {
	out := make([]Secret, 0, len(stored))
	for _, sec := range stored {
		if !envName.MatchString(sec.Name) {
			continue // AgentBox's own, like the browser cookies
		}
		out = append(out, Secret{Project: sec.Project, Agent: sec.Agent, Name: sec.Name, UpdatedAt: sec.UpdatedAt, LeadManaged: sec.LeadManaged, Delivery: sec.Delivery, SharedInto: sec.SharedInto})
	}
	return out
}

// Layers is what can reach one agent, scope by scope, from the widest to the
// narrowest: the global secrets, those other projects share with its project,
// its project's own, and its own. A name in a narrower layer overrides the
// same name in a wider one (agent > project > shared > global), which is the
// order ForAgent applies them in.
type Layers struct {
	Global, Shared, Project, Own []Secret
}

// Layers reads them for one agent; an agent of "" has no own layer.
func (s Store) Layers(ctx context.Context, project, agent string) (Layers, error) {
	if err := s.ready(); err != nil {
		return Layers{}, err
	}
	l, err := s.layers(ctx, project, agent)
	if err != nil {
		return Layers{}, err
	}
	return Layers{Global: without(l.global), Shared: without(l.shared), Project: without(l.project), Own: without(l.own)}, nil
}

// sealedLayers is Layers before the ciphertext is dropped.
type sealedLayers struct {
	global, shared, project, own []state.Secret
}

// all is every layer, the narrower after the wider it overrides.
func (l sealedLayers) all() []state.Secret {
	return slices.Concat(l.global, l.shared, l.project, l.own)
}

func (s Store) layers(ctx context.Context, project, agent string) (l sealedLayers, err error) {
	if l.global, err = s.State.Secrets(ctx, state.GlobalProject, ""); err != nil {
		return sealedLayers{}, err
	}
	if project == "" || project == state.GlobalProject {
		return l, nil
	}
	if l.shared, err = s.State.SharedSecrets(ctx, project); err != nil {
		return sealedLayers{}, err
	}
	if l.project, err = s.State.Secrets(ctx, project, ""); err != nil {
		return sealedLayers{}, err
	}
	if agent != "" {
		if l.own, err = s.State.Secrets(ctx, project, agent); err != nil {
			return sealedLayers{}, err
		}
	}
	return l, nil
}

// ForAgent is what one agent gets, opened and ready to write into it: the
// global secrets, then those shared with its project, then its project's, then
// its own, each overriding the one before it under the same name. Names are sorted,
// so an unchanged set renders to an unchanged file.
func (s Store) ForAgent(ctx context.Context, project, agent string) ([]Value, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	l, err := s.layers(ctx, project, agent)
	if err != nil {
		return nil, err
	}
	byName := map[string]Value{}
	for _, sec := range l.all() {
		if !envName.MatchString(sec.Name) {
			continue
		}
		value, err := s.open(sec.Value)
		if err != nil {
			return nil, fmt.Errorf("%s of %s: %w", sec.Name, scopeName(sec), err)
		}
		byName[sec.Name] = Value{Name: sec.Name, Value: value, Delivery: sec.Delivery}
	}
	values := make([]Value, 0, len(byName))
	for _, v := range byName {
		values = append(values, v)
	}
	slices.SortFunc(values, func(a, b Value) int { return strings.Compare(a.Name, b.Name) })
	return values, nil
}

// LearnAll tells internal/redact every stored value, of every scope and
// project, so chat transcripts, events and memory show each as
// ‹secret:NAME› (redact.Mask). Set teaches it each new value as it is stored;
// the daemon calls this once as it starts. A value that can't be opened is
// skipped: its name is all an error could say, and the rest still count.
func (s Store) LearnAll(ctx context.Context) error {
	if err := s.ready(); err != nil {
		return err
	}
	all, err := s.State.AllSecrets(ctx)
	if err != nil {
		return err
	}
	known := make([]redact.Known, 0, len(all))
	var failed []string
	for _, sec := range all {
		if !envName.MatchString(sec.Name) {
			continue // browser cookies, kept as one document, never in a transcript whole
		}
		value, err := s.open(sec.Value)
		if err != nil {
			failed = append(failed, sec.Name+" of "+scopeName(sec))
			continue
		}
		known = append(known, redact.Known{Name: sec.Name, Value: value})
	}
	redact.Learn(known)
	if len(failed) > 0 {
		return fmt.Errorf("couldn't open %s to mask in transcripts", strings.Join(failed, ", "))
	}
	return nil
}

func scopeName(sec state.Secret) string {
	switch {
	case sec.Project == state.GlobalProject:
		return "the global secrets"
	case sec.Agent == "":
		return sec.Project
	}
	return sec.Project + "/" + sec.Agent
}

// NamesForAgent is the names of every secret one agent gets, delivered or
// not, sorted. Nothing is decrypted: the brief and the app's lists only ever
// need these.
func (s Store) NamesForAgent(ctx context.Context, project, agent string) ([]string, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	l, err := s.layers(ctx, project, agent)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, sec := range l.all() {
		if envName.MatchString(sec.Name) && !slices.Contains(names, sec.Name) {
			names = append(names, sec.Name)
		}
	}
	slices.Sort(names)
	return names, nil
}

// DeliveredForAgent is the secrets one agent can use, by name and how, sorted:
// what its brief lists. Nothing is decrypted, and a secret delivered neither
// way isn't there.
func (s Store) DeliveredForAgent(ctx context.Context, project, agent string) ([]Secret, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	l, err := s.layers(ctx, project, agent)
	if err != nil {
		return nil, err
	}
	byName := map[string]Secret{}
	for _, sec := range without(slices.Concat(l.shared, l.project, l.own)) {
		byName[sec.Name] = sec
	}
	var out []Secret
	for _, sec := range byName {
		if sec.Delivery.Delivered() {
			out = append(out, sec)
		}
	}
	slices.SortFunc(out, func(a, b Secret) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

// EnvFile renders the file written inside an agent, sourced by the per-agent
// env file. Only a secret the user opted into the environment is there with its
// value; one the secret proxy injects is there as Placeholder, so that a client
// that refuses to start without its variable starts, and the proxy replaces
// what it sends; any other isn't there at all. Values are single-quoted with
// POSIX escaping, so a value holding quotes, spaces, newlines or a $ arrives
// byte for byte. caFile, when there is a proxied secret, is the proxy's CA
// inside the machine, which the runtimes that don't read the system's store
// are pointed at.
func EnvFile(values []Value, caFile string) string {
	var b strings.Builder
	b.WriteString("# Written by AgentBox: the secrets you were given (agentbox secrets).\n")
	b.WriteString("# A secret AgentBox adds to your HTTPS requests is here as " + Placeholder + ".\n")
	proxied := false
	for _, v := range values {
		switch {
		case v.Delivery.Env:
			b.WriteString("export " + v.Name + "=" + quote(v.Value) + "\n")
		case v.Delivery.Host != "":
			b.WriteString("export " + v.Name + "=" + Placeholder + "\n")
			proxied = true
		}
	}
	if proxied && caFile != "" {
		b.WriteString("export NODE_EXTRA_CA_CERTS=" + quote(caFile) + "\n")
		b.WriteString("export REQUESTS_CA_BUNDLE=" + SystemBundle + "\n")
		b.WriteString("export SSL_CERT_FILE=" + SystemBundle + "\n")
	}
	return b.String()
}

// quote is POSIX single quoting: everything inside is literal, and a single
// quote is spliced in from outside. The same rule as shellQuote in
// internal/agent, kept here because this file is rendered without it.
func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// Resolve opens the one secret an agent holds under a name: its own, or else
// its project's, or else one shared with its project, or else the global one —
// the value ForAgent would give it. An
// agent of "" starts at the project's. It is how a connector that sends a
// secret as a header gets its value, on the host, at the moment it relays a
// request.
func (s Store) Resolve(ctx context.Context, project, agent, secretName string) (string, error) {
	if err := s.ready(); err != nil {
		return "", err
	}
	if !envName.MatchString(secretName) {
		return "", fmt.Errorf("secret %s: %w", secretName, state.ErrNotFound)
	}
	scopes := [][2]string{{project, agent}, {project, ""}}
	for i, sc := range scopes {
		if i > 0 && sc == scopes[i-1] {
			continue
		}
		sec, err := s.State.Secret(ctx, sc[0], sc[1], secretName)
		if err == nil {
			return s.open(sec.Value)
		}
		if !errors.Is(err, state.ErrNotFound) {
			return "", err
		}
	}
	shared, err := s.State.SharedSecrets(ctx, project)
	if err != nil {
		return "", err
	}
	for _, sec := range shared {
		if sec.Name == secretName {
			return s.open(sec.Value)
		}
	}
	sec, err := s.State.Secret(ctx, state.GlobalProject, "", secretName)
	if err != nil {
		return "", err
	}
	return s.open(sec.Value)
}

// Own opens a secret of exactly one scope, with nothing inherited: what a
// project itself stores under a name, for the code that copies a project's
// secrets in or out and must not mistake a global or a shared one for the
// project's.
func (s Store) Own(ctx context.Context, project, agent, secretName string) (string, error) {
	if err := s.ready(); err != nil {
		return "", err
	}
	sec, err := s.State.Secret(ctx, project, agent, secretName)
	if err != nil {
		return "", err
	}
	return s.open(sec.Value)
}

// Seal encrypts a value under the machine's secrets key, for another package
// that keeps its own sealed columns: the connectors' OAuth tokens.
func (s Store) Seal(value string) ([]byte, error) { return s.seal(value) }

// Open decrypts what Seal sealed.
func (s Store) Open(sealed []byte) (string, error) { return s.open(sealed) }

// seal encrypts a value: nonce, then AES-256-GCM ciphertext.
func (s Store) seal(value string) ([]byte, error) {
	aead, err := s.aead()
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return aead.Seal(nonce, nonce, []byte(value), nil), nil
}

// open decrypts a stored value. A value that won't open is reported as what it
// is — the key isn't the one it was sealed with — rather than as corruption,
// because a lost or replaced secrets.key is the way this really happens.
func (s Store) open(sealed []byte) (string, error) {
	aead, err := s.aead()
	if err != nil {
		return "", err
	}
	if len(sealed) < aead.NonceSize() {
		return "", errors.New("the stored value is too short to be a sealed secret")
	}
	nonce, body := sealed[:aead.NonceSize()], sealed[aead.NonceSize():]
	plain, err := aead.Open(nil, nonce, body, nil)
	if err != nil {
		return "", fmt.Errorf("this secret can't be opened with %s: set it again, or restore the key it was stored under", s.KeyPath)
	}
	return string(plain), nil
}

func (s Store) aead() (cipher.AEAD, error) {
	key, err := s.key()
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// KeySize is AES-256's key length.
const KeySize = 32

// key reads the machine's secrets key, creating it on first use. The key is
// created with a link from a temporary file, which fails if the key already
// exists, so two writers can't each install a different key and make the
// other's secrets unreadable.
func (s Store) key() ([]byte, error) {
	if s.KeyPath == "" {
		return nil, errors.New("no secrets key path: the daemon builds this store with one")
	}
	key, err := readKey(s.KeyPath)
	if err == nil || !errors.Is(err, fs.ErrNotExist) {
		return key, err
	}
	if err := os.MkdirAll(filepath.Dir(s.KeyPath), 0o700); err != nil {
		return nil, err
	}
	fresh := make([]byte, KeySize)
	if _, err := rand.Read(fresh); err != nil {
		return nil, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.KeyPath), ".secrets.key-*")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return nil, err
	}
	if _, err := tmp.WriteString(base64.StdEncoding.EncodeToString(fresh) + "\n"); err != nil {
		_ = tmp.Close()
		return nil, err
	}
	if err := tmp.Close(); err != nil {
		return nil, err
	}
	if err := os.Link(tmp.Name(), s.KeyPath); err != nil {
		// Somebody else created it between the read and the link: theirs is
		// the key everything is sealed under.
		return readKey(s.KeyPath)
	}
	return fresh, nil
}

func readKey(path string) ([]byte, error) {
	stored, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(stored)))
	if err != nil || len(key) != KeySize {
		return nil, fmt.Errorf("%s isn't an AgentBox secrets key (%d base64 bytes expected): move it aside to start over, and set the secrets again", path, KeySize)
	}
	return key, nil
}
