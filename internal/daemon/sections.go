package daemon

import (
	"errors"
	"net/http"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/projecticon"
	"agentbox/internal/state"
)

// Sections, and the order of the projects in them
// (D79).
//
// Every one of these ends by publishing a project event with no name on it,
// which is how a window that isn't the one that did it hears that the list
// changed rather than one project.

func sectionInfo(sec state.Section) api.Section {
	return api.Section{ID: sec.ID, Name: sec.Name, Position: sec.Position, Collapsed: sec.Collapsed, Color: sec.Color, Description: sec.Description,
		IconKind: sec.Icon.Kind, Icon: sec.Icon.Value, IconVersion: sec.Icon.Version, CreatedAt: sec.CreatedAt}
}

// getSectionIcon answers GET /v1/sections/{id}/icon: the icon with an
// image's data, which the list leaves out.
func (s *Server) getSectionIcon(w http.ResponseWriter, r *http.Request) error {
	ic, _, err := s.store.SectionIcon(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	out := api.SectionIcon{Kind: ic.Kind, Icon: ic.Value}
	if ic.Kind == state.SectionIconImage {
		out.Image = projecticon.DataURL(ic.MIME, ic.Image)
	}
	return writeJSON(w, http.StatusOK, out)
}

// setSectionIcon answers PUT /v1/sections/{id}/icon: an emoji, a symbol or
// an image, checked as a project's chosen icon is (projecticons.go).
func (s *Server) setSectionIcon(w http.ResponseWriter, r *http.Request) error {
	var req api.SetSectionIconRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	given := 0
	for _, v := range []string{req.Emoji, req.Symbol, req.Image} {
		if v != "" {
			given++
		}
	}
	var kind, value, mime string
	var data []byte
	var err error
	switch {
	case given != 1:
		return errors.New("choose an emoji, a symbol or an image, one of them")
	case req.Emoji != "":
		kind = state.SectionIconEmoji
		if value, err = projecticon.ParseEmoji(req.Emoji); err != nil {
			return err
		}
	case req.Symbol != "":
		kind, value = state.SectionIconSymbol, req.Symbol
	default:
		kind = state.SectionIconImage
		if data, mime, err = projecticon.ParseImage(req.Image); err != nil {
			return err
		}
	}
	sec, err := s.store.SetSectionIcon(r.Context(), r.PathValue("id"), kind, value, data, mime, time.Now())
	if err != nil {
		return err
	}
	s.listChanged()
	return writeJSON(w, http.StatusOK, sectionInfo(sec))
}

// resetSectionIcon answers DELETE /v1/sections/{id}/icon: the folder again.
func (s *Server) resetSectionIcon(w http.ResponseWriter, r *http.Request) error {
	sec, err := s.store.ResetSectionIcon(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	s.listChanged()
	return writeJSON(w, http.StatusOK, sectionInfo(sec))
}

func (s *Server) listSections(w http.ResponseWriter, r *http.Request) error {
	sections, err := s.store.Sections(r.Context())
	if err != nil {
		return err
	}
	out := make([]api.Section, 0, len(sections))
	for _, sec := range sections {
		out = append(out, sectionInfo(sec))
	}
	return writeJSON(w, http.StatusOK, out)
}

func (s *Server) addSection(w http.ResponseWriter, r *http.Request) error {
	var req api.AddSectionRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	sec, err := s.store.AddSection(r.Context(), req.Name, time.Now())
	if err != nil {
		return err
	}
	s.listChanged()
	return writeJSON(w, http.StatusCreated, sectionInfo(sec))
}

func (s *Server) updateSection(w http.ResponseWriter, r *http.Request) error {
	var req api.UpdateSectionRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	sec, err := s.store.UpdateSection(r.Context(), r.PathValue("id"), state.SectionUpdate{
		Name: req.Name, Collapsed: req.Collapsed, Color: req.Color, Description: req.Description,
	})
	if err != nil {
		return err
	}
	s.listChanged()
	return writeJSON(w, http.StatusOK, sectionInfo(sec))
}

// removeSection deletes the section and nothing else: the projects that were
// in it go back to being in no section, and are still there.
func (s *Server) removeSection(w http.ResponseWriter, r *http.Request) error {
	if err := s.store.RemoveSection(r.Context(), r.PathValue("id")); err != nil {
		return err
	}
	s.listChanged()
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) setProjectLayout(w http.ResponseWriter, r *http.Request) error {
	var req api.ProjectLayout
	if err := readJSON(r, &req); err != nil {
		return err
	}
	layout := state.Layout{Loose: req.Loose}
	for _, sp := range req.Sections {
		layout.Sections = append(layout.Sections, state.SectionProjects{ID: sp.ID, Projects: sp.Projects})
	}
	if err := s.store.SetProjectLayout(r.Context(), layout); err != nil {
		return err
	}
	s.listChanged()
	out, err := s.projectList(r.Context())
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, out)
}

// listChanged says the projects list itself moved — a section, or an order —
// rather than any one project.
func (s *Server) listChanged() {
	s.events.publish(api.EventProject, api.ProjectChange{})
}
