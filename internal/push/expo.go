// Package push sends notifications to the phone app (mobile/) through Expo's
// push service, which hands them to Apple's and Google's: the daemon posts to
// it directly, with no relay of AgentBox's own. A phone registers the Expo
// push token its app was given (expo-notifications), which names the app's
// EAS project and the device; Expo holds the APNs and FCM credentials of that
// project, so the daemon needs none.
package push

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"strings"
	"time"
)

// ExpoURL is Expo's send endpoint.
const ExpoURL = "https://exp.host/--/api/v2/push/send"

// maxBatch is the most messages Expo takes in one request, and maxReceipts the
// most receipts it is asked for.
const (
	maxBatch    = 100
	maxReceipts = 1000
)

// Message is one notification to one phone.
type Message struct {
	To    string            `json:"to"`
	Title string            `json:"title"`
	Body  string            `json:"body,omitempty"`
	Data  map[string]string `json:"data,omitempty"`
	// Sound "default" plays the phone's notification sound.
	Sound string `json:"sound,omitempty"`
	// Priority "high" wakes an Android phone that dozes.
	Priority string `json:"priority,omitempty"`
	// ChannelID is the Android notification channel, which the app creates.
	ChannelID string `json:"channelId,omitempty"`
	// ThreadID groups an iPhone's notifications, here by project.
	ThreadID string `json:"threadId,omitempty"`
	// CategoryID is the notification category the app registered, whose
	// buttons the notification shows (expo-notifications categories).
	CategoryID string `json:"categoryId,omitempty"`
	// Subtitle is an iPhone's line under the title.
	Subtitle string `json:"subtitle,omitempty"`
	// CollapseID replaces, on an iPhone, the notification shown with the
	// same one; Tag does on Android.
	CollapseID string `json:"collapseId,omitempty"`
	Tag        string `json:"tag,omitempty"`
}

// Ticket is Expo's answer for one message, in the order they were sent, and
// later its receipt, which says what Apple's or Google's service answered.
type Ticket struct {
	Status  string `json:"status"` // "ok" or "error"
	ID      string `json:"id,omitempty"`
	Message string `json:"message,omitempty"`
	Details struct {
		Error string `json:"error,omitempty"`
	} `json:"details"`
}

// Gone says the token no longer reaches a phone: forget it.
func (t Ticket) Gone() bool { return t.Details.Error == "DeviceNotRegistered" }

// Client sends to Expo. The zero value posts to ExpoURL.
type Client struct {
	URL  string
	HTTP *http.Client
}

// IsToken says s looks like an Expo push token.
func IsToken(s string) bool {
	return (strings.HasPrefix(s, "ExponentPushToken[") || strings.HasPrefix(s, "ExpoPushToken[")) && strings.HasSuffix(s, "]") && len(s) < 256
}

// Send posts msgs and returns a ticket for each. An error is the request
// failing as a whole; a message Expo refused is its ticket's.
func (c Client) Send(ctx context.Context, msgs []Message) ([]Ticket, error) {
	var out []Ticket
	for len(msgs) > 0 {
		batch := msgs[:min(len(msgs), maxBatch)]
		msgs = msgs[len(batch):]
		tickets, err := c.send(ctx, batch)
		if err != nil {
			return out, err
		}
		out = append(out, tickets...)
	}
	return out, nil
}

// Receipts is what became of messages Expo took, by their tickets' IDs. One it
// has no receipt for yet, or no longer, isn't there.
func (c Client) Receipts(ctx context.Context, ids []string) (map[string]Ticket, error) {
	out := map[string]Ticket{}
	for len(ids) > 0 {
		batch := ids[:min(len(ids), maxReceipts)]
		ids = ids[len(batch):]
		var got map[string]Ticket
		if err := c.post(ctx, strings.TrimSuffix(cmp.Or(c.URL, ExpoURL), "/send")+"/getReceipts", map[string][]string{"ids": batch}, &got); err != nil {
			return out, err
		}
		maps.Copy(out, got)
	}
	return out, nil
}

func (c Client) send(ctx context.Context, msgs []Message) ([]Ticket, error) {
	var tickets []Ticket
	if err := c.post(ctx, cmp.Or(c.URL, ExpoURL), msgs, &tickets); err != nil {
		return nil, err
	}
	if len(tickets) != len(msgs) {
		return nil, errors.New("expo push: an answer that doesn't match what was sent")
	}
	return tickets, nil
}

// post sends in to Expo and reads the answer's data into out.
func (c Client) post(ctx context.Context, url string, in, out any) error {
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 20 * time.Second}
	}
	res, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return err
	}
	var parsed struct {
		Data   json.RawMessage `json:"data"`
		Errors []struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"errors"`
	}
	bad := json.Unmarshal(raw, &parsed)
	if len(parsed.Errors) > 0 {
		return fmt.Errorf("expo push: %s: %s", parsed.Errors[0].Code, parsed.Errors[0].Message)
	}
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("expo push: HTTP %d: %s", res.StatusCode, strings.TrimSpace(string(raw)))
	}
	if bad == nil {
		bad = json.Unmarshal(parsed.Data, out)
	}
	if bad != nil {
		return fmt.Errorf("expo push: an answer that can't be read: %w", bad)
	}
	return nil
}
