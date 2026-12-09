package plugin

import (
	"strings"
	"unicode"

	lua "github.com/yuin/gopher-lua"
)

// installRegions stages cached presentation frames and exposes explicit byte-to-text conversion.
func (e *engine) installRegions(api *lua.LTable) {
	L := e.L
	methods := L.NewTable()
	methods.RawSetString("create", L.NewFunction(func(L *lua.LState) int {
		var region SurfaceRegion
		decodeTypedValue(L, L.CheckTable(1), &region)
		id := e.reserveSurface("region")
		e.stageSurface(SurfaceMutation{Operation: "region.create", ID: id, Region: &region})
		L.Push(lua.LString(id))
		return 1
	}))
	methods.RawSetString("list", L.NewFunction(func(L *lua.LState) int {
		return pushSurface(L, e.previewSurfaces().Index().Regions)
	}))
	for _, kind := range []string{"get", "set", "delete"} {
		methods.RawSetString(kind, L.NewFunction(func(L *lua.LState) int {
			id := L.CheckString(1)
			region, err := e.previewSurfaces().Region(id)
			if err != nil && kind != "get" && !e.setup && L.Get(map[string]int{"set": 3, "delete": 2}[kind]) == lua.LNil && e.surfaces.regionOnItsWay(id, e.owner) {
				// the region was created by a callback whose work the host has not taken in yet. a frame for it
				// can wait for the next one; a removal is sent after the creation, so the region is never left
				// on screen with nobody to redraw or remove it.
				if kind == "delete" {
					e.emit(L, Effect{Name: "surface.apply", Argument: id, Data: SurfaceMutation{Operation: "region.delete", ID: id, Latest: true, Owner: e.owner, Lease: e.surfaceLease()}})
				}
				return 0
			}
			if err != nil {
				L.RaiseError("regions.%s: %v", kind, err)
			}
			if kind == "get" {
				return pushSurface(L, region)
			}
			mutation := SurfaceMutation{Operation: "region." + kind, ID: id, Expected: region.Revision}
			if kind == "set" {
				decodeTypedValue(L, L.CheckTable(2), &region)
				mutation.Region = &region
				// a frame replaces the whole region and a removal ends it, so neither depends on what was there.
				mutation.Latest = L.Get(3) == lua.LNil
				mutation.Expected = surfaceRevision(L, 3, mutation.Expected)
			} else {
				mutation.Latest = L.Get(2) == lua.LNil
				mutation.Expected = surfaceRevision(L, 2, mutation.Expected)
			}
			delta := e.stageSurface(mutation)
			if delta.Region != nil {
				L.Push(lua.LNumber(delta.Region.Revision))
				return 1
			}
			return 0
		}))
	}
	api.RawSetString("regions", methods)
	ui := api.RawGetString("ui").(*lua.LTable)
	ui.RawSetString("decode", L.NewFunction(func(L *lua.LState) int {
		text := L.CheckString(1)
		if len(text) > 4<<20 {
			L.RaiseError("ui.decode input exceeds 4 mib")
		}
		L.Push(lua.LString(strings.Map(func(r rune) rune {
			if unicode.IsControl(r) && r != '\n' && r != '\t' {
				return -1
			}
			return r
		}, text)))
		return 1
	}))
}
