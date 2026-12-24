package github

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// Identity is who a GitHub account is, as far as committing goes: enough to
// write commits GitHub credits to it, and to tell whether an identity
// configured elsewhere already is it.
type Identity struct {
	ID    int64  `json:"id"`
	Login string `json:"login"`
	// Name is the account's display name, "" when it has none.
	Name string `json:"name,omitempty"`
	// Email is its public email, "" when it shows none.
	Email string `json:"email,omitempty"`
	// Emails are its verified addresses, when the token may read them
	// (user:email or user); none otherwise.
	Emails []string `json:"emails,omitempty"`
}

// NoReply is the address GitHub keeps for the account, which it credits to
// it whatever the account's email settings: "<id>+<login>@users.noreply.github.com".
func (i Identity) NoReply() string {
	if i.ID == 0 {
		return i.Login + "@users.noreply.github.com"
	}
	return fmt.Sprintf("%d+%s@users.noreply.github.com", i.ID, i.Login)
}

// CommitName is the name commits by the account carry: its display name, or
// its login.
func (i Identity) CommitName() string {
	if n := strings.TrimSpace(i.Name); n != "" {
		return n
	}
	return i.Login
}

// CommitEmail is the address commits by the account carry: its public email,
// or its noreply one. Not its primary email when that isn't public: the
// account chose to keep it private, and GitHub can refuse a push that shows
// it ("Block command line pushes that expose my email").
func (i Identity) CommitEmail() string {
	if e := strings.TrimSpace(i.Email); e != "" {
		return e
	}
	return i.NoReply()
}

// Owns reports whether email is one of the account's: its public email, one
// of its verified ones, or either form of its noreply address.
func (i Identity) Owns(email string) bool {
	email = strings.TrimSpace(email)
	if email == "" || i.Login == "" {
		return false
	}
	known := append([]string{i.Email, i.NoReply(), i.Login + "@users.noreply.github.com"}, i.Emails...)
	for _, k := range known {
		if strings.EqualFold(strings.TrimSpace(k), email) {
			return true
		}
	}
	return false
}

// Identity asks GitHub who the token's account is. Its verified emails are
// read too when the token may; a token that may not (the scopes AgentBox's
// sign-in asks for don't include user:email) still gives the rest.
func (c Client) Identity(ctx context.Context) (Identity, error) {
	var id Identity
	if err := c.get(ctx, "/user", &id); err != nil {
		return Identity{}, err
	}
	if id.Login == "" {
		return Identity{}, errors.New("GitHub gave no login for the token")
	}
	var emails []struct {
		Email    string `json:"email"`
		Verified bool   `json:"verified"`
	}
	if err := c.get(ctx, "/user/emails", &emails); err == nil {
		for _, e := range emails {
			if e.Verified && e.Email != "" {
				id.Emails = append(id.Emails, e.Email)
			}
		}
	}
	return id, nil
}

// Account is a GitHub account anybody can look up: ID is its number, which it
// keeps when its login changes, and Type User for a person's.
type Account struct {
	ID    int64  `json:"id"`
	Login string `json:"login"`
	Type  string `json:"type"`
}

// Account looks an account up by its login.
func (c Client) Account(ctx context.Context, login string) (Account, error) {
	var out Account
	if err := c.get(ctx, "/users/"+url.PathEscape(login), &out); err != nil {
		return Account{}, err
	}
	if out.ID == 0 || out.Login == "" {
		return Account{}, fmt.Errorf("GitHub gave no account for %s", login)
	}
	return out, nil
}
