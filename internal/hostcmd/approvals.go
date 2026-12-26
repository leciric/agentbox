package hostcmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Approval is a command the user let this computer run for a connector.
type Approval struct {
	Spec
	// Path is the program Command was when it was approved: what is run,
	// whatever comes earlier on the PATH later.
	Path string `json:"path"`
	// Values is the digest of the variables' values.
	Values     string    `json:"values"`
	ApprovedAt time.Time `json:"approvedAt"`
}

// approvals are kept in one file on the host (paths.ConnectorApprovals),
// which only the host's side writes.
type approvals struct {
	file string
	mu   sync.Mutex
}

func (a *approvals) read() (map[string]Approval, error) {
	all := map[string]Approval{}
	b, err := os.ReadFile(a.file)
	if errors.Is(err, fs.ErrNotExist) {
		return all, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &all); err != nil {
		return nil, fmt.Errorf("%s: %w", a.file, err)
	}
	return all, nil
}

func (a *approvals) all() (map[string]Approval, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.read()
}

func (a *approvals) change(fn func(map[string]Approval)) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	all, err := a.read()
	if err != nil {
		return err
	}
	fn(all)
	b, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(a.file), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(a.file), ".connector-approvals-*") // 0600
	if err != nil {
		return err
	}
	_, err = tmp.Write(b)
	if err = errors.Join(err, tmp.Close()); err == nil {
		err = os.Rename(tmp.Name(), a.file)
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
	}
	return err
}
