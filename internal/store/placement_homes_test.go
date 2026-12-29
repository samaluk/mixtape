package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/n0mahd/mixtape/internal/core/catalog"
	"github.com/n0mahd/mixtape/internal/core/kernel"
)

func TestHomesSidecarRoundTripAndPlacementsCompat(t *testing.T) {
	knowledge := t.TempDir()
	var p catalog.Placements
	pl := catalog.Placement{Off: []kernel.HarnessKind{kernel.HarnessCodex}}
	pl.SetInHome("work", false)
	pl.SetInHome(catalog.DefaultHomeName, false)
	p.Set(catalog.PrivateHome(), "demo", pl)

	if _, err := WritePlacements(knowledge, p, ""); err != nil {
		t.Fatalf("WritePlacements: %v", err)
	}

	// placements.toml must NOT contain homes-off so older mxtp clients keep reading it cleanly.
	pBytes, err := os.ReadFile(filepath.Join(knowledge, catalog.PlacementsFile)) // #nosec G304 -- test temp path
	if err != nil {
		t.Fatalf("read placements.toml: %v", err)
	}
	if strings.Contains(string(pBytes), "homes-off") {
		t.Fatalf("placements.toml should not hold homes-off:\n%s", pBytes)
	}
	// homes.toml holds the per-home exclusions.
	hBytes, err := os.ReadFile(filepath.Join(knowledge, catalog.HomesFile)) // #nosec G304 -- test temp path
	if err != nil {
		t.Fatalf("read homes.toml: %v", err)
	}
	if !strings.Contains(string(hBytes), `off = ["default", "work"]`) {
		t.Fatalf("homes.toml missing expected off list:\n%s", hBytes)
	}

	got, hash, err := ReadPlacements(knowledge)
	if err != nil {
		t.Fatalf("ReadPlacements: %v", err)
	}
	gotPl := got.Global["demo"]
	if gotPl.InHome("work") || gotPl.InHome(catalog.DefaultHomeName) || !gotPl.InHome("other") {
		t.Fatalf("unexpected merged placement: %+v", gotPl)
	}
	if gotPl.Wants(kernel.HarnessCodex) {
		t.Fatalf("lost off=[codex] from placements.toml")
	}

	// Clearing all homes-off removes mixtape/homes.toml completely.
	gotPl.HomesOff = nil
	got.Set(catalog.PrivateHome(), "demo", gotPl)
	if _, err = WritePlacements(knowledge, got, hash); err != nil {
		t.Fatalf("WritePlacements clear homes: %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(knowledge, catalog.HomesFile)); !os.IsNotExist(statErr) {
		t.Fatalf("expected homes.toml removed when empty, got %v", statErr)
	}

	// Invalid homes.toml entries are rejected.
	for _, bad := range []string{
		"[project.site.demo]\noff = [\"work\"]\n",
		"[global.demo]\noff = [\"Not A Name\"]\n",
		"[global.demo]\nunknown = [\"work\"]\n",
	} {
		if _, badErr := ParseHomes(bad); badErr == nil {
			t.Errorf("ParseHomes accepted %q", bad)
		}
	}
}
