package plugin

import "testing"

// deferredFixture supplies real creator owners and native request data for private transition tests.
func deferredFixture(t *testing.T) (*engine, *Invocation, InvocationStart) {
	t.Helper()
	e := moduleProviderFixture(t)
	e.L.SetContext(t.Context())
	if err := e.L.DoString(`for _, name in ipairs({ "creator", "other" }) do
	package.preload[name] = function()
		return { setup = function() end }
	end
	wraith.plugins.load(name)
end
wraith.providers.register("deferred", {
	models = function() end,
	show = function() end,
	chat = function() end,
})`); err != nil {
		t.Fatal(err)
	}
	r := &Runtime{ctx: t.Context(), manifest: cloneManifest(e.manifest), surfaces: e.surfaces, invocations: e.invocations}
	call, start := beginTestInvocation(t, r, `{"array":[],"object":{},"value":null}`)
	e.owner = e.packages["creator"].owner
	e.invocationID = call.ID
	e.effects = nil
	e.dirty = false
	return e, call, start
}
