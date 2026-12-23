package daemon

import (
	"context"
	"fmt"
	"io"

	"agentbox/internal/api"
	"agentbox/internal/bridgecheck"
	"agentbox/internal/hostincus"
)

// The doctor's checks of what host setup makes in Incus: the default
// profile's root disk, incusbr0 and the profile's network device. Without
// them no instance can be made, so neither the base image nor any agent. Each
// fixes itself with what the image build runs first (hostincus.Ensure), as one
// job for all three, then the bridge's own check.

// incusHostFix is the key of the one job fixing all three.
const incusHostFix = "incus-host"

// incusHostChecks are the three checks, failing ones fixed by --fix.
func (s *Server) incusHostChecks(ctx context.Context) []api.DoctorCheck {
	st, err := hostincus.Inspect(ctx, s.cfg.Incus)
	root := api.DoctorCheck{ID: "incus-root", Title: "Root disk", Status: api.DoctorOK}
	bridge := api.DoctorCheck{ID: "incus-bridge", Title: "Network bridge", Status: api.DoctorOK, Message: hostincus.Bridge + " is there"}
	nic := api.DoctorCheck{ID: "incus-nic", Title: "Network device", Status: api.DoctorOK}
	if err != nil {
		root.Status, root.Message, root.Fix = api.DoctorWarn, "couldn't read the default profile: "+firstLine(err), "sudo agentbox host setup"
		return []api.DoctorCheck{root}
	}
	switch {
	case !st.RootDisk:
		root.Status, root.Message = api.DoctorFail, "the default profile has no root disk, so Incus can make no instance"
	case !st.PoolExists:
		root.Status, root.Message = api.DoctorFail, fmt.Sprintf("the default profile's root disk is on the storage pool %q, which doesn't exist", st.Pool)
	default:
		root.Message = fmt.Sprintf("instances get one on the storage pool %q", st.Pool)
	}
	if !st.BridgeExists {
		bridge.Status, bridge.Message = api.DoctorFail, hostincus.Bridge+" doesn't exist, so agents get no network"
	}
	switch {
	case !st.NIC:
		nic.Status, nic.Message = api.DoctorFail, "the default profile has no network device, so instances get no network"
	case !st.NICOK():
		nic.Status, nic.Message = api.DoctorFail, fmt.Sprintf("the default profile's network device is on %s, which doesn't exist", st.Network)
	case st.Network == "":
		nic.Message = "the default profile's network device is your own"
	default:
		nic.Message = "instances join " + st.Network
	}
	job := s.runningDoctorFix(incusHostFix)
	checks := []api.DoctorCheck{root, bridge, nic}
	for i := range checks {
		if checks[i].Status == api.DoctorOK {
			continue
		}
		checks[i].Fix, checks[i].AutoFix = "agentbox doctor --fix, or sudo agentbox host setup", true
		if job != "" {
			checks[i].Job, checks[i].AutoFix = job, false
		}
	}
	return checks
}

// isIncusHostCheck reports whether id is one of incusHostChecks'.
func isIncusHostCheck(id string) bool {
	return id == "incus-root" || id == "incus-bridge" || id == "incus-nic"
}

// startIncusHostFix starts the job that makes what's missing, or returns the
// one already doing it: --fix asks once for each failing check.
func (s *Server) startIncusHostFix() (string, error) {
	if j := s.runningDoctorFix(incusHostFix); j != "" {
		return j, nil
	}
	if err := s.refuseGuest("setting up Incus"); err != nil {
		return "", err
	}
	j, err := s.launchJob("doctor-fix", incusHostFix, func(ctx context.Context, log io.Writer) (any, error) {
		if err := hostincus.Ensure(ctx, s.cfg.Incus, log); err != nil {
			return nil, err
		}
		res, err := bridgecheck.Check(ctx, bridgecheck.System(s.cfg.Incus))
		if err != nil {
			_, _ = fmt.Fprintf(log, "Couldn't check %s: %v\n", bridgecheck.Bridge, err)
		} else if res.Message != "" {
			_, _ = fmt.Fprintln(log, res.Message)
		}
		return nil, nil
	})
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	if s.doctorFixes == nil {
		s.doctorFixes = map[string]string{}
	}
	s.doctorFixes[incusHostFix] = j.ID
	s.mu.Unlock()
	return j.ID, nil
}
