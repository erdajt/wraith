package plugin

import "testing"

func TestManagerViewValidatesBindingsBeforeRegisteringResources(t *testing.T) {
	openManagerRuntime(t, `local view=require("wraith.manager.view")
for _, options in ipairs({
 false, 1, "invalid", {position=false}, {keys=false},
 {unknown=true}, {position="diagonal"}, {keys={missing="m"}},
 {keys={refresh="q"}}, {keys={confirm="a"}}, {keys={sync="i"}},
 {keys={refresh="<CR>"}}, {keys={close="<CR>"}}, {keys={refresh="<invalid>"}},
}) do
 assert(not pcall(view.new,{},options))
end
assert(type(view.new({}, {position="center",keys={inspect=false,sync="a",close="Q"}}).open)=="function")
assert(type(view.new({}, {position="below",keys={close="<CR>",inspect=false}}).open)=="function")
assert(type(view.new({}, {keys={refresh="z",install="zz"}}).open)=="function")
assert(#wraith.buffers.list()==0 and #wraith.windows.list()==0)`)
}
