package hostcmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"agentbox/internal/api"
)

// The user approves a command on the computer that will run it: the app and
// `agentbox connector approve` ask this handler, on the supervisor's own
// socket (paths.VMSocket), which nothing in the VM can connect to, or on the
// daemon's where the daemon runs on the computer itself. What it shows comes
// from the daemon; what is then approved is exactly what was shown, or
// refused.

// Routes adds the approval routes to mux.
func (h *Host) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET "+api.HostConnectorsPath+"/{id}", func(w http.ResponseWriter, r *http.Request) {
		answer(w)(h.Show(r.Context(), r.PathValue("id")))
	})
	mux.HandleFunc("POST "+api.HostConnectorsPath+"/{id}/approve", func(w http.ResponseWriter, r *http.Request) {
		var req api.ApproveHostConnectorRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
			answer(w)(api.HostConnector{}, err)
			return
		}
		answer(w)(h.Approve(r.Context(), r.PathValue("id"), req))
	})
}

func answer(w http.ResponseWriter) func(api.HostConnector, error) {
	return func(c api.HostConnector, err error) {
		w.Header().Set("Content-Type", "application/json")
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(api.Error{Error: err.Error()})
			return
		}
		_ = json.NewEncoder(w).Encode(c)
	}
}

// askTimeout is how long the daemon has to say what a connector would run.
const askTimeout = 10 * time.Second

func (h *Host) ask(ctx context.Context, id string) (Spec, map[string]string, error) {
	if id == "" {
		return Spec{}, nil, errors.New("which connector?")
	}
	ch := make(chan told, 1)
	h.mu.Lock()
	if h.link == nil {
		h.mu.Unlock()
		return Spec{}, nil, errors.New("AgentBox's daemon isn't connected: is it running?")
	}
	if h.asked == nil {
		h.asked = map[string][]chan told{}
	}
	h.asked[id] = append(h.asked[id], ch)
	h.mu.Unlock()
	if err := h.send(message{Ask: id}); err != nil {
		return Spec{}, nil, err
	}
	select {
	case t := <-ch:
		if t.Error != "" || t.Spec == nil {
			return Spec{}, nil, errors.New(t.Error)
		}
		if t.Spec.ID != id {
			return Spec{}, nil, errors.New("AgentBox's daemon answered for another connector")
		}
		if err := t.Spec.Validate(); err != nil {
			return Spec{}, nil, err
		}
		if !sameNames(t.Spec.Env, t.Values) {
			return Spec{}, nil, fmt.Errorf("%s has a variable with no value: set it first", t.Spec.Name)
		}
		return *t.Spec, t.Values, nil
	case <-ctx.Done():
		return Spec{}, nil, ctx.Err()
	case <-time.After(askTimeout):
		return Spec{}, nil, errors.New("AgentBox's daemon didn't answer")
	}
}

// Show is what a connector would run on this computer.
func (h *Host) Show(ctx context.Context, id string) (api.HostConnector, error) {
	s, values, err := h.ask(ctx, id)
	if err != nil {
		return api.HostConnector{}, err
	}
	return h.describe(s, values)
}

func (h *Host) describe(s Spec, values map[string]string) (api.HostConnector, error) {
	path, err := h.resolve(s.Command)
	if err == nil && h.Windows != nil && isWindowsProgram(path) {
		err = h.Windows.check(path, s.Args, s.Env)
	}
	if err != nil {
		return api.HostConnector{}, err
	}
	all, err := h.approvals().all()
	if err != nil {
		return api.HostConnector{}, err
	}
	a, ok := all[s.ID]
	return api.HostConnector{
		ID: s.ID, Name: s.Name, Command: s.Command, Args: append([]string{}, s.Args...), Env: append([]string{}, s.Env...),
		Line: s.Line(), Path: path, Fingerprint: s.Fingerprint(),
		Approved: ok && a.Fingerprint() == s.Fingerprint() && a.Path == path && sameDigest(a.Values, values),
	}, nil
}

// Approve lets this computer run a connector's command, if it is still the
// one the user was shown (Show).
func (h *Host) Approve(ctx context.Context, id string, req api.ApproveHostConnectorRequest) (api.HostConnector, error) {
	s, values, err := h.ask(ctx, id)
	if err != nil {
		return api.HostConnector{}, err
	}
	c, err := h.describe(s, values)
	if err != nil {
		return api.HostConnector{}, err
	}
	if req.Fingerprint != c.Fingerprint || req.Path != c.Path {
		return api.HostConnector{}, errors.New("what it runs changed since you were shown it: look at it again")
	}
	err = h.approvals().change(func(all map[string]Approval) {
		all[id] = Approval{Spec: s, Path: c.Path, Values: digest(values), ApprovedAt: time.Now()}
	})
	if err != nil {
		return api.HostConnector{}, err
	}
	h.logf("connector %s: the user approved %s", c.Name, c.Path)
	c.Approved = true
	return c, h.hello()
}

func (h *Host) revoke(id string) error {
	all, err := h.approvals().all()
	if err != nil {
		return err
	}
	if _, ok := all[id]; !ok {
		return nil
	}
	return h.approvals().change(func(all map[string]Approval) { delete(all, id) })
}
