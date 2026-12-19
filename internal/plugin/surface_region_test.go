package plugin

import (
	"strings"
	"testing"
)

func TestSurfaceRegionOrderRevisionsAndDisposal(t *testing.T) {
	s := newSurfaceStore("regions")
	lease, _ := s.registerOwner("plugin")
	var ids []string
	for _, owner := range []string{"config", "plugin"} {
		id, _ := s.Reserve(owner, "region")
		frame := SurfaceRegion{Slot: "header", Lines: []string{owner}, Links: []SurfaceLink{{Start: 0, End: 1, Action: "notify", Argument: owner}}}
		delta, err := s.Apply(SurfaceMutation{Operation: "region.create", ID: id, Owner: owner, Lease: s.OwnerLease(owner), Region: &frame})
		if err != nil || delta.Region.Revision != 1 {
			t.Fatalf("create: %+v, %v", delta, err)
		}
		frame.Links[0].Argument = "input mutated"
		delta.Region.Links[0].Argument = "delta mutated"
		ids = append(ids, id)
	}
	index := s.Index()
	if len(index.Regions) != 2 || index.Regions[0].ID != ids[0] || index.Regions[0].Order >= index.Regions[1].Order {
		t.Fatalf("creation order: %+v", index)
	}
	frame, _ := s.Region(ids[1])
	if frame.Links[0].Argument != "plugin" {
		t.Fatal("input or delta aliases committed links")
	}
	frame.Lines[0] = "updated"
	mutation := SurfaceMutation{Operation: "region.set", ID: ids[1], Owner: "plugin", Lease: lease, Expected: 1, Region: &frame}
	delta, err := s.Apply(mutation)
	if err != nil || delta.Region.Revision != 2 {
		t.Fatalf("update: %+v, %v", delta, err)
	}
	if _, err := s.Apply(mutation); err == nil {
		t.Fatal("stale frame accepted")
	}
	delta.Region.Lines[0] = "detached"
	stored, _ := s.Region(ids[1])
	if stored.Lines[0] != "updated" {
		t.Fatal("delta aliases committed frame")
	}
	stored.Links[0].Argument = "changed link"
	mutation.Region, mutation.Expected = &stored, stored.Revision
	linked, err := s.Apply(mutation)
	if err != nil || linked.Region.Revision != 3 {
		t.Fatalf("link-only revision: %+v, %v", linked, err)
	}
	mutation.Expected = 3
	if same, err := s.Apply(mutation); err != nil || same.Region.Revision != 3 {
		t.Fatalf("identical link changed revision: %+v, %v", same, err)
	}
	s.RevokeOwner("plugin")
	if remaining := s.Index().Regions; len(remaining) != 1 || remaining[0].ID != ids[0] {
		t.Fatalf("previous frame not restored: %+v", remaining)
	}
}

func TestRegionLinksValidateWholeGraphemesAndBounds(t *testing.T) {
	for _, test := range []struct {
		name, line string
		links      []SurfaceLink
		valid      bool
	}{
		{"adjacent", "é界\t👩‍💻", []SurfaceLink{{0, 2, "notify", ""}, {2, 7, "notify", strings.Repeat("x", 8192)}}, true},
		{"combining", "é", []SurfaceLink{{0, 1, "notify", ""}}, false},
		{"emoji", "👩‍💻", []SurfaceLink{{1, 3, "notify", ""}}, false},
		{"overlap", "ab", []SurfaceLink{{0, 2, "notify", ""}, {1, 2, "notify", ""}}, false},
		{"outside", "a", []SurfaceLink{{0, 2, "notify", ""}}, false},
		{"negative", "a", []SurfaceLink{{-1, 1, "notify", ""}}, false},
		{"empty", "a", []SurfaceLink{{1, 1, "notify", ""}}, false},
		{"nul", "a", []SurfaceLink{{0, 1, "notify", "\x00"}}, false},
		{"binary", "a", []SurfaceLink{{0, 1, "notify", "\xff"}}, false},
		{"large argument", "a", []SurfaceLink{{0, 1, "notify", strings.Repeat("x", 8193)}}, false},
		{"maximum action", "a", []SurfaceLink{{0, 1, strings.Repeat("x", 128), ""}}, true},
		{"large action", "a", []SurfaceLink{{0, 1, strings.Repeat("x", 129), ""}}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			frame := SurfaceRegion{Slot: "context", Lines: []string{test.line}, Links: test.links}
			if err := validateRegionLinks(frame); (err == nil) != test.valid {
				t.Fatalf("valid=%v: %v", test.valid, err)
			}
		})
	}

	links := make([]SurfaceLink, regionLinkLimit+1)
	for i := range links {
		links[i] = SurfaceLink{i, i + 1, "notify", ""}
	}
	frame := SurfaceRegion{Slot: "header", Lines: []string{strings.Repeat("x", len(links))}, Links: links[:regionLinkLimit]}
	if err := validateRegionLinks(frame); err != nil {
		t.Fatal(err)
	}
	frame.Links = links
	if err := validateRegionLinks(frame); err == nil {
		t.Fatal("excess links accepted")
	}
	frame.Links, frame.Slot = links[:1], "body"
	if err := validateRegionLinks(frame); err == nil {
		t.Fatal("unsupported slot accepted links")
	}
}

func TestSurfaceRegionRejectsInvalidFramesWithoutConsumingReservation(t *testing.T) {
	s := newSurfaceStore("regions")
	id, _ := s.Reserve("config", "region")
	for _, frame := range []SurfaceRegion{
		{Slot: "unknown"}, {Slot: "header", Lines: []string{"a", "b"}},
		{Slot: "sidebar"}, {Slot: "body", Width: 10},
		{Slot: "context", Lines: []string{"a", "b"}},
		{Slot: "context", Lines: []string{"é"}, Links: []SurfaceLink{{0, 1, "notify", ""}}},
		{Slot: "footer", Lines: []string{"\x1b[31m"}},
	} {
		if _, err := s.Apply(SurfaceMutation{Operation: "region.create", ID: id, Owner: "config", Lease: s.OwnerLease("config"), Region: &frame}); err == nil {
			t.Fatalf("invalid frame accepted: %+v", frame)
		}
	}
	frame := SurfaceRegion{Slot: "context", Lines: []string{"ready"}}
	if _, err := s.Apply(SurfaceMutation{Operation: "region.create", ID: id, Owner: "config", Lease: s.OwnerLease("config"), Region: &frame}); err != nil {
		t.Fatal(err)
	}
}

func TestContextRegionRejectsInvalidReplacement(t *testing.T) {
	s := newSurfaceStore("context")
	id, _ := s.Reserve("config", "region")
	frame := SurfaceRegion{Slot: "context", Lines: []string{"ready"}}
	mutation := SurfaceMutation{Operation: "region.create", ID: id, Owner: "config", Lease: s.OwnerLease("config"), Region: &frame}
	if _, err := s.Apply(mutation); err != nil {
		t.Fatal(err)
	}

	mutation.Operation, mutation.Expected = "region.set", 1
	frame.Lines = []string{"one", "two"}
	if _, err := s.Apply(mutation); err == nil {
		t.Fatal("two-line replacement accepted")
	}
	current, _ := s.Region(id)
	if current.Revision != 1 || len(current.Lines) != 1 || current.Lines[0] != "ready" {
		t.Fatal("rejected publication changed the frame")
	}
}
