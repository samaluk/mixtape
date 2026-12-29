package store

import (
	"slices"
	"strings"
	"testing"

	"github.com/n0mahd/mixtape/internal/core/catalog"
	"github.com/n0mahd/mixtape/internal/core/kernel"
)

func TestPlacementsOnlyOwnersRoundTrip(t *testing.T) {
	raw := `[global.org-guide]
only-owners = ["https://GitHub.com/Acme/", "gitlab.example.com/platform"]
`
	pl, err := ParsePlacements(raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	got := pl.Of(catalog.PrivateHome(), kernel.Slug("org-guide"))
	want := []string{"github.com/acme", "gitlab.example.com/platform"}
	if !slices.Equal(got.OnlyOwners, want) {
		t.Fatalf("OnlyOwners = %v, want %v", got.OnlyOwners, want)
	}
	if got.Global() {
		t.Fatalf("expected Global() == false when OnlyOwners is set")
	}
	if !got.MatchesOwner("github.com/Acme/service-a") {
		t.Fatalf("expected case-insensitive owner match")
	}
	if got.MatchesOwner("github.com/acme-other/service-a") {
		t.Fatalf("expected boundary-safe owner match (no partial prefix match)")
	}

	rendered, err := RenderPlacements(pl)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if !strings.Contains(rendered, `only-owners = ["github.com/acme", "gitlab.example.com/platform"]`) {
		t.Fatalf("rendered missing canonical only-owners:\n%s", rendered)
	}
	reparsed, err := ParsePlacements(rendered)
	if err != nil {
		t.Fatalf("reparse: %v", err)
	}
	if !slices.Equal(reparsed.Of(catalog.PrivateHome(), kernel.Slug("org-guide")).OnlyOwners, want) {
		t.Fatalf("round-trip mismatch: %+v", reparsed)
	}
}

func TestPlacementsOnlyOwnersRejectsInvalidAndProject(t *testing.T) {
	for _, bad := range []string{
		"[global.demo]\nonly-owners = [\"acme\"]\n",
		"[global.demo]\nonly-owners = [\"github.com/acme/repo\"]\n",
		"[global.demo]\nonly-owners = [\"localhost/acme\"]\n",
		"[project.demo.local]\nonly-owners = [\"github.com/acme\"]\n",
	} {
		if _, parseErr := ParsePlacements(bad); parseErr == nil {
			t.Fatalf("expected error for:\n%s", bad)
		}
	}
}
