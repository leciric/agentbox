package daemon

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"agentbox/internal/agent"
	"agentbox/internal/api"
	"agentbox/internal/image"
)

// The daemon moves the base image's agent tools on by itself: when the image
// was provisioned by this AgentBox's image version, with the components the
// installation wants, and only its tools differ from tools.txt, it updates
// them in place in the background (image.UpdateTools). The current base stays
// in use until the updated one replaces it. If the update fails, the base is
// left as it was and Setup says why and offers the rebuild: a rebuild
// downloads gigabytes, and what failed the update (the network, a pin whose
// check fails) would usually fail it too, so it is yours to start. A
// different image version or other components ask you for a rebuild, as
// Setup always has.

// imageWork is what the daemon is doing to the base image, under Server.mu.
type imageWork struct {
	// busy is set while any job works on the base image, a build you started
	// included: they all make agentbox-base-next, so only one may run.
	busy bool
	// phase is where the daemon's own update has got to, job the job doing
	// it, and err why it failed.
	phase imagePhase
	job   string
	err   error
	// build is the image-build job started last (imagebuild.go), which the
	// top bar follows: the daemon's own updates leave it alone.
	build string
	// failures is how many builds in a row have failed, and failedAt when
	// the last one did: what needs the image doesn't start another before
	// imageRetryWait says (awaitImage). A build that succeeds clears them.
	failures int
	failedAt time.Time
}

type imagePhase int

const (
	imageIdle            imagePhase = iota
	imageUpdatingTools              // updating the tools in place
	imageUpdateFailed               // it failed: the old base stays, and rebuilding is yours
	imageUpdateCancelled            // it was cancelled: the old base stays until you rebuild or AgentBox starts again
)

// claimImage reserves the base image for one job; false means another has it.
func (s *Server) claimImage() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.image.busy {
		return false
	}
	s.image.busy = true
	return true
}

func (s *Server) releaseImage() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.image.busy = false
}

func (s *Server) imageState() imageWork {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.image
}

func (s *Server) setImagePhase(update func(w *imageWork)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	update(&s.image)
}

// basePlan is what the base image on this machine needs, with the tools at
// the versions "Keep Claude Code up to date" moved them to (toolupdates.go).
func (s *Server) basePlan(ctx context.Context) (image.Plan, image.Installed, error) {
	overrides, err := s.store.ToolOverrides(ctx)
	if err != nil {
		return image.Plan{}, image.Installed{}, err
	}
	return s.basePlanWith(ctx, overrides)
}

// basePlanWith is what the base image needs with the tools at the versions
// overrides says.
func (s *Server) basePlanWith(ctx context.Context, overrides image.Overrides) (image.Plan, image.Installed, error) {
	built, err := image.Ready(ctx, s.cfg.Incus)
	if err != nil {
		return image.Plan{}, image.Installed{}, err
	}
	var installed image.Installed
	if built {
		if installed, err = image.InstalledBuild(ctx, s.cfg.Incus); err != nil {
			return image.Plan{}, image.Installed{}, err
		}
	}
	wanted, err := s.imageComponents(ctx)
	if err != nil {
		return image.Plan{}, image.Installed{}, err
	}
	return image.PlanFor(built, installed, wanted, overrides), installed, nil
}

// updateBaseTools starts updating the base image's tools when that is all it
// needs. Run calls it at start, which is also when an upgraded AgentBox first
// runs.
func (s *Server) updateBaseTools(ctx context.Context) {
	plan, _, err := s.basePlan(ctx)
	if err != nil {
		return
	}
	s.startToolsUpdate(plan)
}

// startToolsUpdate starts updating the base image's tools, when plan says that
// is all it needs and nothing else is working on it. It is safe to call again
// and again, and Setup does whenever it finds the tools behind. After an
// update failed or was cancelled it leaves the image to you, until a build
// you start succeeds or the daemon starts again.
func (s *Server) startToolsUpdate(plan image.Plan) {
	if plan.Action != image.NeedsTools || s.jobs == nil {
		return
	}
	if s.disk != nil && s.diskStatus().Level == agent.DiskFull {
		// It copies the base image: Setup asks again once there's room.
		return
	}
	s.mu.Lock()
	if s.image.busy || s.image.phase == imageUpdateFailed || s.image.phase == imageUpdateCancelled {
		s.mu.Unlock()
		return
	}
	s.image = imageWork{busy: true, phase: imageUpdatingTools, build: s.image.build}
	s.mu.Unlock()

	j, err := s.jobs.start("image-tools", image.SnapshotRef(), func(ctx context.Context, log io.Writer) (any, error) {
		s.logf("job image-tools started")
		// The plan that started this may be stale by now: another job may have
		// changed the image since. Now that the image is ours, look again.
		plan, _, err := s.basePlan(ctx)
		if err == nil && plan.Action == image.NeedsTools {
			err = image.UpdateTools(ctx, s.cfg.Incus, s.cfg.User, plan, log)
		}
		switch {
		case err == nil:
			s.setImagePhase(func(w *imageWork) { *w = imageWork{build: w.build} })
			return map[string]string{"snapshot": image.SnapshotRef(), "toolsVersion": plan.ToolsVersion}, nil
		case ctx.Err() != nil:
			// Cancelled, from Setup or because the daemon is stopping: not
			// again until the next start, or a cancel would only restart it.
			s.setImagePhase(func(w *imageWork) { *w = imageWork{phase: imageUpdateCancelled, build: w.build} })
		default:
			s.logf("job image-tools failed: %v", err)
			_, _ = fmt.Fprintf(log, "==> %v\n==> Agents keep using the current image. Rebuild it from Setup to get the new tools\n", err)
			s.setImagePhase(func(w *imageWork) { *w = imageWork{phase: imageUpdateFailed, err: err, build: w.build} })
		}
		return nil, err
	})
	if err != nil {
		s.setImagePhase(func(w *imageWork) { *w = imageWork{build: w.build} })
		s.logf("image-tools: %v", err)
		return
	}
	s.setImagePhase(func(w *imageWork) {
		if w.phase == imageUpdatingTools && w.job == "" {
			w.job = j.info.ID
		}
	})
}

// baseImageCheck is Setup's check of the base image.
func (s *Server) baseImageCheck(plan image.Plan, installed image.Installed, wanted image.Components) api.SetupCheck {
	base := api.SetupCheck{ID: "image", Title: "Base image", Required: true, Status: api.SetupMissing, Fix: "agentbox image build"}
	// A build you started holds nothing up: Setup carries on, and what needs
	// the image waits for it (imagebuild.go).
	if j := s.runningImageBuild(); j != nil {
		base.Job = j.snapshot().ID
		if plan.Action == image.NeedsBuild {
			base.Status = api.SetupBuilding
			base.Detail = "building in the background: carry on with Setup. Agents you create wait for it and start by themselves"
		} else {
			base.Status = api.SetupUpdating
			base.Detail = "rebuilding in the background: agents keep using the current image until the new one is ready"
		}
		return base
	}
	failed := ""
	if j := s.lastImageBuild(); j != nil && j.snapshot().Status == api.JobFailed {
		failed = "the last build failed (" + buildError(j.snapshot()) + "): "
	}
	switch plan.Action {
	case image.NeedsBuild:
		base.Detail = failed + "not built yet"
	case image.NeedsRebuild:
		base.Status = api.SetupOutdated
		if installed.Version != image.Version {
			base.Detail = failed + fmt.Sprintf("built by an older AgentBox (version %s, now %s): rebuild it for the latest agent tools", cmpOr(installed.Version, "unknown"), image.Version)
		} else {
			// A component turned on since the build asks for a rebuild the same
			// way a version bump does: it is in the settings but not in the
			// image, and only a build puts it there.
			base.Detail = failed + fmt.Sprintf("built with %s, and you now want %s: rebuild it", installed.Components.Summary(), wanted.Summary())
		}
	case image.NeedsTools:
		s.startToolsUpdate(plan)
		work := s.imageState()
		// The image agents use still works, so neither of these holds anything
		// up: they say why its tools are behind, and offer the rebuild.
		switch work.phase {
		case imageUpdateFailed:
			base.Status = api.SetupWarn
			base.Detail = fmt.Sprintf("updating its agent tools failed: %s. Agents keep using it as it is; rebuild it for the new tools", firstLine(work.err))
			return base
		case imageUpdateCancelled:
			base.Status = api.SetupWarn
			base.Detail = "updating its agent tools was cancelled. Agents keep using it as it is; rebuild it for the new tools, or restart AgentBox to update them in place"
			return base
		}
		// Updating, or about to: another job may hold the image for now.
		base.Status, base.Job = api.SetupUpdating, work.job
		base.Detail = "Updating agent tools… " + describeTools(plan) + ". Agents keep using the current image until it's done"
	default:
		base.Status = api.SetupOK
		base.Detail = "ready, version " + installed.Version + ", agent tools " + installed.ToolsVersion
		if wanted != (image.Components{}) {
			base.Detail += ", with " + wanted.Summary()
		}
	}
	return base
}

// describeTools says what an update installs and removes.
func describeTools(plan image.Plan) string {
	var parts []string
	if n := len(plan.Install); n == len(plan.Tools) {
		parts = append(parts, "all of them, to record which the image has")
	} else if n > 0 {
		specs := make([]string, 0, n)
		for _, t := range plan.Install {
			specs = append(specs, t.Spec)
		}
		parts = append(parts, "installing "+strings.Join(specs, ", "))
	}
	if n := len(plan.Remove); n > 0 {
		specs := make([]string, 0, n)
		for _, t := range plan.Remove {
			specs = append(specs, t.Spec)
		}
		parts = append(parts, "removing "+strings.Join(specs, ", "))
	}
	return "(" + strings.Join(parts, "; ") + ")"
}
