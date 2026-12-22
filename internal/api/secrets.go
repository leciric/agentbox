package api

import "time"

// The secrets API: the keys and tokens you hand to agents. In its own file
// because of the one rule that shapes all of it — **no response here ever
// carries a value**. A secret's value is written, once, into the agent that
// gets it; it is never read back, by this API or by the app
// (D52).

// Secret is one stored secret, without its value: its name, where it lives,
// when the value was last written, and which agents hold it now.
type Secret struct {
	Name string `json:"name"`
	// Scope is "global" (every agent of every project gets it), "project"
	// (every agent of the project gets it), "shared" (another project's, which
	// every agent of this one gets while it is shared) or "agent". Of two
	// secrets of the same name, the narrower scope is the one an agent gets:
	// agent > project > shared > global.
	Scope string `json:"scope"`
	// Project is empty for a global secret.
	Project string `json:"project"`
	// Agent is empty for a project or global secret.
	Agent string `json:"agent,omitempty"`
	// UpdatedAt is when the value was last written.
	UpdatedAt time.Time `json:"updatedAt"`
	// Agents are the agents this secret is delivered into, by ref. A project
	// secret lists every agent of the project that has it now; an agent secret
	// lists that one agent. An agent created later gets it too.
	Agents []string `json:"agents"`
	// Warning, for a name an AI tool picks its credential by (ANTHROPIC_API_KEY),
	// says that the tool won't use it while signed in to an account: AgentBox
	// keeps it out of the tool's own environment (internal/toolcreds).
	Warning string `json:"warning,omitempty"`
	// Delivery is how the secret reaches its agents.
	Delivery SecretDelivery `json:"delivery"`
	// LeadManaged, for a project secret, means the project's lead keeps it
	// fresh and may fulfil agents' credential requests for it with the stored
	// value, by name (questions fulfil): it never reads the value either.
	LeadManaged bool `json:"leadManaged"`
	// Overridden, in a project's or an agent's list, is a global or shared
	// secret that list's agents don't get because a narrower scope has one of
	// the same name. It is listed so the override is visible, not delivered.
	Overridden bool `json:"overridden,omitempty"`
	// OverriddenBy, for a global secret, are the scopes that have their own of
	// the same name and so don't get it: projects ("pawly") and agents
	// ("pawly/agent-01"). Removing one of those gives the global back.
	OverriddenBy []string `json:"overriddenBy,omitempty"`
	// SharedWith, for a project secret, is the projects it is shared with:
	// their agents get it too, as it is now, until the share stops.
	SharedWith []string `json:"sharedWith,omitempty"`
	// SharedFrom, for a shared secret, is the project it belongs to, where
	// alone it can be changed. Project is the one it is shared with.
	SharedFrom string `json:"sharedFrom,omitempty"`
}

// SecretDelivery is how a secret reaches the agents that get it. Its value
// stays outside their machines unless Env is set: with a Host, the daemon's
// secret proxy sets Header to Prefix+value on each HTTPS request an agent makes
// to Host, and the agent's variable holds a stand-in. With neither, the
// secret is stored and no agent sees it.
type SecretDelivery struct {
	// Host is an HTTPS host name, like api.openai.com; "" maps it to none.
	Host string `json:"host"`
	// Header is the request header that carries it, like Authorization.
	Header string `json:"header"`
	// Prefix goes before the value in the header, like "Bearer ".
	Prefix string `json:"prefix"`
	// Env puts the value itself in the agent's environment, where every
	// command it runs can read it. Off unless the user turns it on.
	Env bool `json:"env"`
}

// SetSecretRequest is the body of PUT .../secrets/{name}. Value is the only
// place a value appears in this API, and only ever on the way in.
// LeadManaged, when set, marks a project secret as the lead's to keep
// fresh, or not; left out, a new secret isn't and a stored one stays as it
// was, so a lead refreshing the value doesn't have to say it again.
type SetSecretRequest struct {
	Value       string `json:"value"`
	LeadManaged *bool  `json:"leadManaged,omitempty"`
}

// SecretSettingsRequest is the body of PATCH .../projects/{project}/secrets/{name}:
// what can change about a project secret without giving its value again.
type SecretSettingsRequest struct {
	LeadManaged bool `json:"leadManaged"`
}

// LeadSecretShareRequest is the body of a lead's share, ask and unshare of a
// secret: the other project, by its name or slug. Whose secret it is, the
// route says; share and ask are answered once the user has.
type LeadSecretShareRequest struct {
	Project string `json:"project"`
}

// LeadSecretSettingsRequest is a lead's change to one of its project's own
// secrets. What is left out stays as it is; an empty Host maps the secret to
// none.
type LeadSecretSettingsRequest struct {
	Host        *string `json:"host,omitempty"`
	Header      *string `json:"header,omitempty"`
	Prefix      *string `json:"prefix,omitempty"`
	Env         *bool   `json:"env,omitempty"`
	LeadManaged *bool   `json:"leadManaged,omitempty"`
}

// ChatSecretApproval is what a card asking the user about a secret shows
// (ChatPermission.Secret): names and settings, never the value.
type ChatSecretApproval struct {
	Name string `json:"name"`
	// From is the project the secret belongs to, and To the one it would be
	// shared with, by what the user calls them; To is empty on a change to the
	// secret's own settings.
	From string `json:"from"`
	To   string `json:"to,omitempty"`
	// Delivery is how it reaches agents, once approved. A share of a secret
	// From doesn't have has none.
	Delivery *SecretDelivery `json:"delivery,omitempty"`
	// Before is how it reaches them now, on a change to its settings, with
	// LeadManagedBefore and LeadManaged for whether the lead manages it.
	Before            *SecretDelivery `json:"before,omitempty"`
	LeadManagedBefore bool            `json:"leadManagedBefore,omitempty"`
	LeadManaged       bool            `json:"leadManaged,omitempty"`
	// Note is what else to know before answering.
	Note string `json:"note,omitempty"`
}

// FulfilCredentialResponse is what the lead learns from fulfilling an
// agent's request for a lead-managed secret: the answered request and when
// the value the agent now has was stored. Never the value.
type FulfilCredentialResponse struct {
	Question   Question  `json:"question"`
	ValueSetAt time.Time `json:"valueSetAt"`
}

// BrowserCookies is a project's browser cookie import, as the app and the
// command line see it: how many cookies, the sites they cover and when, never
// a cookie. The cookies come either from the user's own installed browser,
// read and decrypted directly (Source names the browser and profile), or from
// an export they made (cookies.txt, or a cookie extension's or Playwright's
// JSON; Source is then empty and Format names the kind). Either way they are
// sealed as a project secret and set into the Chromium of agents created after
// the import, the first time it starts.
type BrowserCookies struct {
	Imported bool `json:"imported"`
	// Domains is what was imported: the sites picked for a file export, or
	// every site for a browser import. Sites is the per-site cookie count.
	Domains    []string       `json:"domains"`
	Sites      []CookieDomain `json:"sites,omitempty"`
	Cookies    int            `json:"cookies"`
	Format     string         `json:"format,omitempty"`
	Source     string         `json:"source,omitempty"`
	ImportedAt *time.Time     `json:"importedAt,omitempty"`
}

// BrowserProfile is one profile of a browser installed on the host, for the
// user to import from. Keyring, when set, names the browser's entry in the
// host keyring whose secret the desktop app must fetch (the Go daemon in the
// VM can't reach it) and pass to the import.
type BrowserProfile struct {
	ID          string `json:"id"`
	Browser     string `json:"browser"`
	BrowserName string `json:"browserName"`
	Engine      string `json:"engine"`
	Name        string `json:"name"`
	Keyring     string `json:"keyring,omitempty"`
	// AppBound is set for a Chromium profile on Windows, whose cookies are
	// sealed with app-bound encryption the daemon in the VM can't open: the
	// desktop app reads them on the host (main/browsercookies.ts) and seals
	// them through ImportDecryptedCookiesRequest, not ImportFromBrowserRequest.
	AppBound bool `json:"appBound,omitempty"`
	// ProfileDir is the profile's sub-directory (Default, Profile 1, …), which
	// the host passes to the browser as --profile-directory when it reads an
	// app-bound profile.
	ProfileDir string `json:"profileDir,omitempty"`
}

// BrowserProfiles is the browsers found installed on the host.
type BrowserProfiles struct {
	Profiles []BrowserProfile `json:"profiles"`
}

// ImportedCookie is one cookie the desktop app read and decrypted on the host
// (a Windows app-bound browser, over CDP) for the daemon to seal. Its fields
// are the DevTools Storage cookie shape, as cookieimport.Cookie. Value is a
// secret: it is sealed like one and never shown again.
type ImportedCookie struct {
	Domain   string `json:"domain"`
	Name     string `json:"name"`
	Value    string `json:"value"`
	Path     string `json:"path"`
	Expires  int64  `json:"expires,omitempty"`
	Secure   bool   `json:"secure,omitempty"`
	HTTPOnly bool   `json:"httpOnly,omitempty"`
	SameSite string `json:"sameSite,omitempty"`
}

// ImportDecryptedCookiesRequest seals cookies the desktop app already read and
// decrypted on the host, for a Windows app-bound browser the daemon in the VM
// can't open itself. Source names the browser and profile, for the card.
type ImportDecryptedCookiesRequest struct {
	Source  string           `json:"source"`
	Cookies []ImportedCookie `json:"cookies"`
}

// ImportFromBrowserRequest imports every cookie of one installed browser
// profile. KeyringSecret is the browser's keyring passphrase, fetched on the
// host by the desktop app for a Chromium profile with a Keyring; empty for
// Firefox, or when it couldn't be fetched (then only unencrypted and
// legacy-keyed cookies are read). The secret is used to decrypt and is never
// stored or logged.
type ImportFromBrowserRequest struct {
	ProfileID     string `json:"profileId"`
	KeyringSecret string `json:"keyringSecret"`
}

// BrowserCookiesPreviewRequest is an export to look into before importing it.
type BrowserCookiesPreviewRequest struct {
	Export string `json:"export"`
}

// BrowserCookiesPreview is what an export holds, by site, for the user to
// pick from: counts only.
type BrowserCookiesPreview struct {
	Format  string         `json:"format"`
	Cookies int            `json:"cookies"`
	Domains []CookieDomain `json:"domains"`
}

type CookieDomain struct {
	Domain  string `json:"domain"`
	Cookies int    `json:"cookies"`
}

// ImportBrowserCookiesRequest is the body of PUT .../browser-cookies: the
// export, and the domains to keep of it. Cookies of other domains are
// dropped before anything is stored.
type ImportBrowserCookiesRequest struct {
	Export  string   `json:"export"`
	Domains []string `json:"domains"`
}
