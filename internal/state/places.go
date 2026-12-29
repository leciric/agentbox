package state

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"agentbox/internal/trace"
)

// Places: where a project's agents may run. An account profile says which
// places its projects may use and which one their new agents go to, beside its
// accounts, and a project may override either: which are allowed
// (Project.OwnPlaces) and its default (Project.OwnDefaultPlace), apart, so that
// a project with a default of its own still loses a place its profile takes
// away.
//
// A place is named by its id (internal/api/places.go): "local", "machine:<id>"
// for another computer, "pool:<name>". Every computer, those added later
// included, is allowed at once with Places.AllComputers; a pool, which is
// somewhere else's machines, is only ever allowed by name. Nothing is allowed
// by being connected: a new pool is in no profile until it is put in one. The
// exception is a pool of a hub on the user's own AgentBox Connect account
// (Store.SetAccountPools): it is as much theirs as their computers, and is
// allowed with them.
//
// What a place's name stands for can change: a pool forgotten, or connected
// again to another hub, is taken out of every list first (ForgetPlace).

const (
	PlaceLocal         = "local"
	PlaceMachinePrefix = "machine:"
	PlacePoolPrefix    = "pool:"
)

// ErrPlaceRefused is an agent asked for somewhere its project may not use.
var ErrPlaceRefused = errors.New("place not allowed")

// Places is where agents may run, and go by default.
type Places struct {
	// AllComputers allows this computer and every other one, and AccountPools.
	AllComputers bool
	// AccountPools are the names of the pools of the hubs on the user's own
	// Connect account, whichever are allowed (Store.SetAccountPools).
	AccountPools []string
	// Allowed are the ids of the places allowed by name, sorted.
	Allowed []string
	// Default is where an agent that names no place goes.
	Default string
}

// Allows reports whether agents may run on the place id.
func (p Places) Allows(id string) bool {
	name, pool := strings.CutPrefix(id, PlacePoolPrefix)
	if p.AllComputers && (!pool || slices.Contains(p.AccountPools, name)) {
		return true
	}
	return slices.Contains(p.Allowed, id)
}

// Pools are the names of the pools allowed.
func (p Places) Pools() []string {
	var out []string
	for _, id := range p.Allowed {
		if name, ok := strings.CutPrefix(id, PlacePoolPrefix); ok {
			out = append(out, name)
		}
	}
	if p.AllComputers {
		for _, name := range p.AccountPools {
			if !slices.Contains(out, name) {
				out = append(out, name)
			}
		}
	}
	return out
}

// SetAccountPools says which connected pools are of hubs on the user's own
// AgentBox Connect account (the pools' file, pool.Config.Account): every
// profile and project read from now on has them in Places.AccountPools.
func (s *Store) SetAccountPools(names []string) {
	names = slices.Clone(names)
	slices.Sort(names)
	s.accountPools.Store(&names)
}

func (s *Store) accountPoolNames() []string {
	if names := s.accountPools.Load(); names != nil {
		return *names
	}
	return nil
}

// PlaceWords is a place's id in a sentence; a computer's is only its id, for
// a caller that doesn't know its name.
func PlaceWords(id string) string {
	if name, ok := strings.CutPrefix(id, PlacePoolPrefix); ok {
		return "the pool " + name
	}
	if machine, ok := strings.CutPrefix(id, PlaceMachinePrefix); ok {
		return "the computer " + machine
	}
	return "this computer"
}

func (p Places) words() string {
	var out []string
	if p.AllComputers {
		out = append(out, "every computer")
	}
	for _, id := range p.Allowed {
		out = append(out, PlaceWords(id))
	}
	if len(out) == 0 {
		return "nowhere"
	}
	return strings.Join(out, ", ")
}

// CheckPlaceID refuses what isn't a place's id.
func CheckPlaceID(id string) error {
	rest, pool := strings.CutPrefix(id, PlacePoolPrefix)
	if !pool {
		var machine bool
		if rest, machine = strings.CutPrefix(id, PlaceMachinePrefix); !machine {
			if id == PlaceLocal {
				return nil
			}
			rest = ""
		}
	}
	if rest == "" || strings.ContainsAny(rest, ", \t\n") {
		return fmt.Errorf("%q isn't a place: use local, machine:<id> or pool:<name>", id)
	}
	return nil
}

func splitPlaces(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, ",")
}

// PlacesChange is a change to a profile's or a project's places; nil leaves a
// part as it is.
type PlacesChange struct {
	AllComputers *bool
	Allowed      *[]string
	Default      *string
}

func (p Places) with(c PlacesChange) (Places, error) {
	if c.AllComputers != nil {
		p.AllComputers = *c.AllComputers
	}
	if c.Allowed != nil {
		p.Allowed = nil
		for _, id := range *c.Allowed {
			if err := CheckPlaceID(id); err != nil {
				return p, err
			}
			p.Allowed = append(p.Allowed, id)
		}
		slices.Sort(p.Allowed)
		p.Allowed = slices.Compact(p.Allowed)
	}
	if c.Default != nil {
		if err := CheckPlaceID(*c.Default); err != nil {
			return p, err
		}
		p.Default = *c.Default
	}
	return p, nil
}

// checkDefault refuses places that leave their default out.
func (p Places) checkDefault(name string) error {
	if p.Allows(p.Default) {
		return nil
	}
	if !p.AllComputers && len(p.Allowed) == 0 {
		return fmt.Errorf("%s needs at least one place its agents may run", name)
	}
	return fmt.Errorf("%s sends new agents to %s by default, so that must be one of the places allowed (%s): allow it, or choose another default",
		name, PlaceWords(p.Default), p.words())
}

// SetAccountProfilePlaces changes a profile's places, refusing a default they
// (as changed) leave out.
func (s *Store) SetAccountProfilePlaces(ctx context.Context, id int64, change PlacesChange) error {
	return s.ChangeAccountProfile(ctx, id, ProfileChange{Places: &change})
}

// ProjectPlacesChange is a change to a project's places. Changing which are
// allowed, or the default, makes that part the project's own; OwnPlaces or
// OwnDefault false follows the profile again.
type ProjectPlacesChange struct {
	PlacesChange
	OwnPlaces, OwnDefault *bool
}

// SetProjectPlaces changes a project's places, refusing a default they (as
// changed) leave out. What it starts overriding starts as it was.
func (s *Store) SetProjectPlaces(ctx context.Context, name string, change ProjectPlacesChange) error {
	p, err := s.Project(ctx, name)
	if err != nil {
		return err
	}
	profile, err := s.AccountProfile(ctx, p.AccountProfile)
	if err != nil {
		return err
	}
	places, err := p.Places.with(change.PlacesChange)
	if err != nil {
		return err
	}
	ownPlaces := p.OwnPlaces || change.AllComputers != nil || change.Allowed != nil
	if change.OwnPlaces != nil {
		ownPlaces = *change.OwnPlaces
	}
	ownDefault := p.OwnDefaultPlace || change.Default != nil
	if change.OwnDefault != nil {
		ownDefault = *change.OwnDefault
	}
	if !ownPlaces {
		places.AllComputers, places.Allowed = profile.Places.AllComputers, profile.Places.Allowed
	}
	if !ownDefault {
		places.Default = profile.Places.Default
	}
	if err := places.checkDefault("the project " + p.Name); err != nil {
		return err
	}
	return s.writeProjectPlaces(ctx, p.Name, places, ownPlaces, ownDefault)
}

// writeProjectPlaces stores a project's own places. projects.placement is its
// own default, "" while it follows its profile's.
func (s *Store) writeProjectPlaces(ctx context.Context, name string, places Places, ownPlaces, ownDefault bool) error {
	def := ""
	if ownDefault {
		def = places.Default
	}
	if !ownPlaces {
		places.AllComputers, places.Allowed = false, nil
	}
	return s.updateProject(ctx, name, `UPDATE projects SET own_places = ?, all_computers = ?, places = ?, placement = ? WHERE name = ?`,
		ownPlaces, places.AllComputers, strings.Join(places.Allowed, ","), def, name)
}

// SetProjectPlacement makes place ("" is this computer) the project's own
// default, as its settings do. Somewhere its places don't allow is allowed
// with it, for this project alone: the user chose it there. The caller has
// checked it.
func (s *Store) SetProjectPlacement(ctx context.Context, name, place string) error {
	if place == "" {
		place = PlaceLocal
	}
	p, err := s.Project(ctx, name)
	if err != nil {
		return err
	}
	change := ProjectPlacesChange{PlacesChange: PlacesChange{Default: &place}}
	if !p.Places.Allows(place) {
		allowed := append(slices.Clone(p.Places.Allowed), place)
		change.Allowed = &allowed
	}
	return s.SetProjectPlaces(ctx, p.Name, change)
}

// PlaceProblem is why the project's default place can't be used now: a
// default of its own that its places no longer allow, or one of its profile's
// that its own don't. "" when it can.
func (p Project) PlaceProblem() string {
	if p.Places.Allows(p.Places.Default) {
		return ""
	}
	return p.CheckPlace(p.Places.Default, "").Error()
}

// CheckPlace refuses the place id for one of p's agents, unless p's places
// allow it. called is the place in words, "" for PlaceWords.
func (p Project) CheckPlace(id, called string) error {
	if p.Places.Allows(id) {
		return nil
	}
	if called == "" {
		called = PlaceWords(id)
	}
	whose := "its profile " + p.AccountProfileName
	fix := "agentbox profile places " + quoteArg(p.AccountProfileName)
	if p.OwnPlaces {
		whose, fix = "its own list of places", "agentbox project places "+p.Name
	}
	return placeRefused{fmt.Sprintf("%s's agents can't run on %s: %s doesn't allow it (it allows %s). The user can allow it with %s --allow %s, or choose another place",
		p.Name, called, whose, p.Places.words(), fix, id)}
}

func quoteArg(s string) string {
	if strings.ContainsAny(s, " \t'\"") {
		return fmt.Sprintf("%q", s)
	}
	return s
}

type placeRefused struct{ msg string }

func (e placeRefused) Error() string        { return e.msg }
func (e placeRefused) Is(target error) bool { return target == ErrPlaceRefused }

// usePlaces reads a project's places as its profile has them, except for what
// it overrides, and Placement from where that sends its agents. p's own are
// its columns: its placement ("" for its profile's default) and own.
func (p *Project) usePlaces(a AccountProfile, own Places) {
	places := a.Places
	if a.ID == 0 { // a profile that is gone: no pool, as a new one has none
		places = Places{AllComputers: true, Default: PlaceLocal, AccountPools: own.AccountPools}
	}
	if p.OwnPlaces {
		places.AllComputers, places.Allowed = own.AllComputers, own.Allowed
	}
	if p.Placement != "" {
		places.Default, p.OwnDefaultPlace = p.Placement, true
	}
	p.Places = places
	p.Placement = ""
	if strings.HasPrefix(places.Default, PlacePoolPrefix) {
		p.Placement = places.Default
	}
}

// ForgetPlace takes a place out of every profile's and project's list, once
// it is gone or stands for something else. A default that was it stays until
// another is chosen (Project.PlaceProblem), and takes no agent: they are made
// on this computer meanwhile, when that is allowed (daemon.placeNew).
func (s *Store) ForgetPlace(ctx context.Context, id string) error {
	tx, err := trace.BeginTx(ctx, s.db)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, table := range []string{"account_profiles", "projects"} {
		if _, err := tx.ExecContext(ctx, `UPDATE `+table+` SET places = trim(replace(',' || places || ',', ',' || ? || ',', ','), ',')
			WHERE instr(',' || places || ',', ',' || ? || ',')`, id, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// PoolProjects maps each pool to the projects that may use it, sorted. A pool
// with no entry has none.
func (s *Store) PoolProjects(ctx context.Context) (map[string][]string, error) {
	projects, err := s.Projects(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string][]string{}
	for _, p := range projects {
		for _, pool := range p.Places.Pools() {
			out[pool] = append(out[pool], p.Name)
		}
	}
	for _, names := range out {
		slices.Sort(names)
	}
	return out, nil
}

// PoolAllows reports whether project's agents may run on pool.
func (s *Store) PoolAllows(ctx context.Context, pool, project string) (bool, error) {
	p, err := s.Project(ctx, project)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	return err == nil && p.Places.Allows(PlacePoolPrefix+pool), err
}

// AllowPoolProject lets project's agents onto pool, as its own choice unless
// its profile allows it already.
func (s *Store) AllowPoolProject(ctx context.Context, pool, project string) error {
	return s.setPoolProject(ctx, pool, project, true)
}

// DisallowPoolProject takes pool out of the places project may use, whatever
// its profile allows. New agents that would still go there are refused.
func (s *Store) DisallowPoolProject(ctx context.Context, pool, project string) error {
	return s.setPoolProject(ctx, pool, project, false)
}

func (s *Store) setPoolProject(ctx context.Context, pool, project string, allow bool) error {
	p, err := s.Project(ctx, project)
	if err != nil {
		return err
	}
	id := PlacePoolPrefix + pool
	if p.Places.Allows(id) == allow {
		return nil
	}
	places := p.Places
	if !allow && places.AllComputers && slices.Contains(places.AccountPools, pool) {
		return fmt.Errorf("%s may use every computer, which the pools of the hubs on your AgentBox Connect account go with: choose its computers one by one instead, with agentbox project places %s --disallow %s", p.Name, p.Name, id)
	}
	if allow {
		places.Allowed = append(slices.Clone(places.Allowed), id)
		slices.Sort(places.Allowed)
	} else {
		places.Allowed = slices.DeleteFunc(slices.Clone(places.Allowed), func(have string) bool { return have == id })
	}
	return s.writeProjectPlaces(ctx, p.Name, places, true, p.OwnDefaultPlace)
}

// SetPoolProjects makes projects the ones that may use pool, and no other.
func (s *Store) SetPoolProjects(ctx context.Context, pool string, projects []string) error {
	all, err := s.Projects(ctx)
	if err != nil {
		return err
	}
	for _, p := range all {
		if err := s.setPoolProject(ctx, pool, p.Name, slices.Contains(projects, p.Name)); err != nil {
			return err
		}
	}
	return nil
}
