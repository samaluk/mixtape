package hubapi

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/n0mahd/mixtape/internal/core/catalog"
	"github.com/n0mahd/mixtape/internal/core/kernel"
)

// adminGlobalSkill resolves the {home} and {name} of a global skill, writing the error
// response itself when there is none.
func (s *State) adminGlobalSkill(w http.ResponseWriter, r *http.Request) (catalog.SkillHome, kernel.Slug, catalog.Placement, bool) {
	fail := func(status int, msg string) (catalog.SkillHome, kernel.Slug, catalog.Placement, bool) {
		writeJSONError(w, status, msg)
		return catalog.SkillHome{}, "", catalog.Placement{}, false
	}
	home, err := s.parseSkillHomeArg(r.PathValue("home"))
	if err != nil {
		return fail(http.StatusBadRequest, err.Error())
	}
	if home.Kind == catalog.SkillHomeProject {
		return fail(http.StatusBadRequest, "Agent homes only apply to global skills; a project's skills load from the project.")
	}
	slug, err := kernel.NewSlug(r.PathValue("name"))
	if err != nil {
		return fail(http.StatusBadRequest, "That isn't a skill name.")
	}
	cat, err := s.Catalog()
	if err != nil {
		return fail(http.StatusInternalServerError, "Couldn't read the store.")
	}
	for i := range cat.Skills {
		if cat.Skills[i].Home == home && cat.Skills[i].Name == slug {
			return home, slug, cat.Placements.Of(home, slug), true
		}
	}
	return fail(http.StatusNotFound, fmt.Sprintf("Skill %s isn't in %s.", slug, home.Key()))
}

// HandleAdminSkillHomesGet serves `GET /api/admin/skills/{home}/{name}/homes`.
func (s *State) HandleAdminSkillHomesGet(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireCLI(w, r); !ok {
		return
	}
	home, slug, pl, ok := s.adminGlobalSkill(w, r)
	if !ok {
		return
	}
	off := pl.HomesOff
	if off == nil {
		off = []kernel.Slug{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"skill":     string(slug),
		"scope":     home.Key(),
		"homes_off": off,
	})
}

type adminSkillHomesReq struct {
	Home  string `json:"home,omitempty"`
	On    *bool  `json:"on,omitempty"`
	Reset bool   `json:"reset,omitempty"`
}

// HandleAdminSkillHomesPost serves `POST /api/admin/skills/{home}/{name}/homes`.
func (s *State) HandleAdminSkillHomesPost(w http.ResponseWriter, r *http.Request) {
	auth, ok := s.requireCLI(w, r)
	if !ok {
		return
	}
	home, slug, _, ok := s.adminGlobalSkill(w, r)
	if !ok {
		return
	}
	var req adminSkillHomesReq
	if err := decodeBoundedJSON(r, DefaultMaxSmallJSONBody, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid request body.")
		return
	}
	outcome, cerr := EditPlacements(s, CLIActor(auth), fmt.Sprintf("Update agent homes for %s", slug), func(p *catalog.Placements) error {
		cur := p.Of(home, slug)
		if req.Reset {
			cur.HomesOff = nil
		} else {
			if req.Home == "" || req.On == nil {
				return errors.New("name a home and whether it is on, or pass reset: true")
			}
			name, err := kernel.NewSlug(req.Home)
			if err != nil {
				return err
			}
			cur.SetInHome(name, *req.On)
		}
		p.Set(home, slug, cur)
		return nil
	})
	if cerr != nil {
		WriteChangeError(w, r, cerr)
		return
	}
	s.writeSavedResponse(r.Context(), w, outcome, []string{catalog.PlacementsFile})
}
