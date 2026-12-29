package store

import (
	"testing"

	"github.com/n0mahd/mixtape/internal/core/catalog"
)

func TestHomesOffRoundTripAndGlobalOnly(t *testing.T) {
	const text = "[global.demo]\nhomes-off = [\"default\", \"work\"]\n"
	p, err := ParsePlacements(text)
	if err != nil {
		t.Fatal(err)
	}
	pl := p.Global["demo"]
	if pl.InHome("work") || pl.InHome(catalog.DefaultHomeName) || !pl.InHome("other") {
		t.Fatalf("unexpected placement %+v", pl)
	}
	out, err := RenderPlacements(p)
	if err != nil {
		t.Fatal(err)
	}
	again, err := ParsePlacements(out)
	if err != nil || len(again.Global["demo"].HomesOff) != 2 {
		t.Fatalf("round trip lost homes-off (%v):\n%s", err, out)
	}
	for _, bad := range []string{
		"[project.site.demo]\nhomes-off = [\"work\"]\n",
		"[global.demo]\nhomes-off = [\"Not A Name\"]\n",
	} {
		if _, badErr := ParsePlacements(bad); badErr == nil {
			t.Errorf("accepted %q", bad)
		}
	}

	// Moving a global skill into a project drops a setting projects can't hold.
	p.Set(catalog.ProjectHome("site"), "demo", pl)
	moved, err := RenderPlacements(p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParsePlacements(moved); err != nil {
		t.Fatalf("placements unreadable after a move: %v\n%s", err, moved)
	}
}
