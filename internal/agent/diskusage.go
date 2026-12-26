package agent

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"

	"agentbox/internal/api"
	"agentbox/internal/image"
	"agentbox/internal/state"
)

// storagePool is the storage pool every agent's machine and every saved base lives
// on; nothing here names another one (Usage.PoolSpace doesn't either).
const storagePool = "default"

// DiskUsageItem is one thing measured: an agent's machine, a project's base,
// a project's media, and so on.
type DiskUsageItem struct {
	Label string
	Bytes int64
	Kind  string // api.DiskItemBaseImage and so on; "" for an agent or a project
	Name  string
	// BuildOutput is how much of an agent's worktree is build output
	// (BuildOutputDirs).
	BuildOutput int64
}

// DiskUsageCategory groups items of one kind, largest first, with its own
// total.
type DiskUsageCategory struct {
	Kind  string // api.DiskMachines and so on
	Label string
	Bytes int64
	Items []DiskUsageItem
}

type DiskUsage struct {
	Total      int64
	Categories []DiskUsageCategory
}

// DiskUsage measures what AgentBox uses on disk: every agent's machine, the
// base image and each project's saved bases (their Incus volumes, which
// works whether or not the instance is running), and worktrees, media,
// state.db and the daemon log from the host filesystem. It is meant to be
// called when asked, not kept warm on a poll: a full pass walks every
// worktree and every media directory on the host.
//
// extra are categories the caller measured itself (the daemon's caches),
// sorted and totalled with the rest.
func (m *Manager) DiskUsage(ctx context.Context, extra ...DiskUsageCategory) (DiskUsage, error) {
	projects, err := m.Store.Projects(ctx)
	if err != nil {
		return DiskUsage{}, err
	}
	agents, err := m.Store.Agents(ctx, "")
	if err != nil {
		return DiskUsage{}, err
	}

	machines := DiskUsageCategory{Kind: api.DiskMachines, Label: "Agent machines"}
	for _, a := range agents {
		if used, err := m.storage().VolumeUsage(ctx, storagePool, a.Instance); err == nil {
			machines.Items = append(machines.Items, DiskUsageItem{Label: a.Ref(), Bytes: used})
		}
	}

	bases := DiskUsageCategory{Kind: api.DiskBases, Label: "Base images and saved bases"}
	if used, err := m.storage().VolumeUsage(ctx, storagePool, image.Base); err == nil {
		bases.Items = append(bases.Items, DiskUsageItem{Label: "Base image", Bytes: used, Kind: api.DiskItemBaseImage})
	}
	for _, p := range projects {
		if used, err := m.storage().VolumeUsage(ctx, storagePool, ProjectBaseInstance(p.Name)); err == nil {
			bases.Items = append(bases.Items, DiskUsageItem{Label: p.Name + " base", Bytes: used, Kind: api.DiskItemProjectBase, Name: p.Name})
		}
		if used, err := m.storage().VolumeUsage(ctx, storagePool, PreviousBaseInstance(p.Name)); err == nil {
			bases.Items = append(bases.Items, DiskUsageItem{Label: p.Name + " base (previous)", Bytes: used, Kind: api.DiskItemPreviousBase, Name: p.Name})
		}
	}

	worktrees := DiskUsageCategory{Kind: api.DiskWorktrees, Label: "Worktrees"}
	for _, a := range agents {
		// One on the share waits for a moment it has room to walk it.
		if a.Worktree == "" || m.shareBusy() && m.onShare(a.Worktree) {
			continue
		}
		// Its build output is measured in the same walk: git lists which
		// directories it is, without looking inside them.
		var build []string
		if _, onPool := PoolOf(a); !onPool && !a.IsLead() {
			build, _ = BuildOutputDirs(a.Worktree)
		}
		if size, built, err := dirSizeWith(a.Worktree, build); err == nil {
			worktrees.Items = append(worktrees.Items, DiskUsageItem{Label: a.Ref(), Bytes: size, BuildOutput: built})
		}
	}

	media := DiskUsageCategory{Kind: api.DiskMedia, Label: "Media"}
	for _, p := range projects {
		if size, err := dirSize(filepath.Join(m.Paths.Media(), p.Name)); err == nil {
			media.Items = append(media.Items, DiskUsageItem{Label: p.Name, Bytes: size})
		}
	}

	state := DiskUsageCategory{Kind: api.DiskState, Label: "state.db and logs"}
	if info, err := os.Stat(m.Paths.StateDB()); err == nil {
		state.Items = append(state.Items, DiskUsageItem{Label: "state.db", Bytes: info.Size(), Kind: api.DiskItemStateDB})
	}
	// The copy made before an update that changed it (state's copy.go).
	copies, _ := filepath.Glob(m.Paths.StateDB() + ".copy-v*")
	for _, c := range copies {
		if info, err := os.Stat(c); err == nil {
			state.Items = append(state.Items, DiskUsageItem{Label: filepath.Base(c), Bytes: info.Size()})
		}
	}
	if info, err := os.Stat(m.Paths.DaemonLog()); err == nil {
		state.Items = append(state.Items, DiskUsageItem{Label: "daemon.log", Bytes: info.Size(), Kind: api.DiskItemDaemonLog})
	}

	categories := append([]DiskUsageCategory{machines, bases, worktrees, media, state}, extra...)
	var total int64
	for i := range categories {
		sortItemsDesc(categories[i].Items)
		categories[i].Bytes = 0
		for _, it := range categories[i].Items {
			categories[i].Bytes += it.Bytes
		}
		total += categories[i].Bytes
	}
	sort.SliceStable(categories, func(i, j int) bool { return categories[i].Bytes > categories[j].Bytes })

	return DiskUsage{Total: total, Categories: categories}, nil
}

func sortItemsDesc(items []DiskUsageItem) {
	sort.SliceStable(items, func(i, j int) bool { return items[i].Bytes > items[j].Bytes })
}

// errShareBusy is a worktree not measured: walking it would cost virtiofsd
// a file for each of its files while the shared home is short of them.
var errShareBusy = errors.New("not measured while the shared home is close to its limit of open files")

// AgentDisk is one agent's two sizes, each with its own error, so a machine
// Incus can't read still shows its worktree.
type AgentDisk struct {
	Machine     int64
	MachineErr  error
	Worktree    int64
	WorktreeErr error
}

// MachineDisk is the bytes an agent's machine holds on the pool, without the
// walk of its worktree AgentDisk adds.
func (m *Manager) MachineDisk(ctx context.Context, a state.Agent) (int64, error) {
	return m.storage().VolumeUsage(ctx, storagePool, a.Instance)
}

// AgentDisk measures one agent: its machine's root disk, the bytes its
// container's volume uses on the pool, and its worktree. It is the
// per-agent slice of DiskUsage and as cheap as that is for one agent, one
// Incus query and one walk of one worktree, which the daemon caches rather
// than repeating on every hover.
func (m *Manager) AgentDisk(ctx context.Context, a state.Agent) AgentDisk {
	var d AgentDisk
	d.Machine, d.MachineErr = m.storage().VolumeUsage(ctx, storagePool, a.Instance)
	if a.Worktree == "" {
		d.WorktreeErr = errors.New(a.Ref() + " has no worktree")
	} else if m.shareBusy() && m.onShare(a.Worktree) {
		d.WorktreeErr = errShareBusy
	} else {
		d.Worktree, d.WorktreeErr = dirSize(a.Worktree)
	}
	return d
}

// dirSizeWith is dirSize, and how much of it is under sub (directories of
// dir, slash-separated and relative to it).
func dirSizeWith(dir string, sub []string) (total, under int64, err error) {
	if len(sub) == 0 {
		total, err = dirSize(dir)
		return total, 0, err
	}
	inside := make(map[string]bool, len(sub))
	for _, s := range sub {
		inside[filepath.Join(dir, filepath.FromSlash(s))] = true
	}
	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && inside[p] {
			n, serr := dirSize(p)
			if serr == nil {
				total += n
				under += n
			}
			return filepath.SkipDir
		}
		if info, err := d.Info(); err == nil && !d.IsDir() {
			total += info.Size()
		}
		return nil
	})
	return total, under, err
}
