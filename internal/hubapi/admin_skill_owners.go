package hubapi

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/n0mahd/mixtape/internal/core/catalog"
	"github.com/n0mahd/mixtape/internal/core/kernel"
)

// adminGlobalSkillForOwners resolves the {home} and {name} of a global skill, writing
// an HTTP error response when the skill is project-scoped, invalid, or missing.
func (s *State) adminGlobalSkillForOwners(w http.ResponseWriter, r *http.Request) (catalog.SkillHome, kernel.Slug, catalog.Placement, bool) {
	fail := func(status int, msg string) (catalog.SkillHome, kernel.Slug, catalog.Placement, bool) {
		writeJSONError(w, status, msg)
		return catalog.SkillHome{}, "", catalog.Placement{}, false
	}
	home, err := s.parseSkillHomeArg(r.PathValue("home"))
	if err != nil {
		return fail(http.StatusBadRequest, err.Error())
	}
	if home.Kind == catalog.SkillHomeProject {
		return fail(http.StatusBadRequest, "Owner limits only apply to global skills; a project's skills already belong to that project.")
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

// HandleAdminSkillOwnersGet serves `GET /api/admin/skills/{home}/{name}/owners`.
func (s *State) HandleAdminSkillOwnersGet(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireCLI(w, r); !ok {
		return
	}
	home, slug, pl, ok := s.adminGlobalSkillForOwners(w, r)
	if !ok {
		return
	}
	owners := pl.OnlyOwners
	if owners == nil {
		owners = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"skill":       string(slug),
		"scope":       home.Key(),
		"only_owners": owners,
	})
}

type adminSkillOwnersReq struct {
	Owner string `json:"owner,omitempty"`
	On    *bool  `json:"on,omitempty"`
	Reset bool   `json:"reset,omitempty"`
}

// HandleAdminSkillOwnersPost serves `POST /api/admin/skills/{home}/{name}/owners`.
func (s *State) HandleAdminSkillOwnersPost(w http.ResponseWriter, r *http.Request) {
	auth, ok := s.requireCLI(w, r)
	if !ok {
		return
	}
	home, slug, _, ok := s.adminGlobalSkillForOwners(w, r)
	if !ok {
		return
	}
	var req adminSkillOwnersReq
	if err := decodeBoundedJSON(r, DefaultMaxSmallJSONBody, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid request body.")
		return
	}
	outcome, cerr := EditPlacements(s, CLIActor(auth), fmt.Sprintf("Update owner limits for %s", slug), func(p *catalog.Placements) error {
		cur := p.Of(home, slug)
		if req.Reset {
			cur.ResetOwners()
		} else {
			if req.Owner == "" || req.On == nil {
				return errors.New("name an owner (<host>/<owner>) and whether to add or remove it, or pass reset: true")
			}
			if err := cur.SetOwner(req.Owner, *req.On); err != nil {
				return err
			}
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
