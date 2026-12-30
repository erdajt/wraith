package plugin

import (
	"strings"
	"testing"

	lua "github.com/yuin/gopher-lua"
)

// TestDialogOptions keeps stable identities and rejects ambiguous or unsafe display values.
func TestDialogOptions(t *testing.T) {
	for _, test := range []struct {
		name, kind, source, want string
	}{
		{"select", "select", `return {"first", {id="target", label="界", detail="scope"}}, {title="choose"}`, ""},
		{"input", "input", `return {title="draft", initial="first\nsecond"}`, ""},
		{"duplicate", "select", `return {{id="x", label="one"}, {id="x", label="two"}}, {}`, "duplicate"},
		{"sparse", "select", `return {[1]="one", [3]="three"}, {}`, "requires"},
		{"named", "select", `return {name="one"}, {}`, "consecutive"},
		{"control", "select", `return {"\027[31m"}, {}`, "control"},
		{"initial control", "input", `return {initial="\000"}`, "control"},
		{"unknown", "input", `return {mystery=true}`, "unknown"},
		{"question", "select", `return {"first", {id="target", label="界", view={title="all", text="a\tb\nc"}}, {label="edit", edit={change=true}}}, {label="approval", enter="target", row="wants it", safe="target", hint="esc rejects", body={lines={"one"}, spans={{start={line=0,column=0}, ["end"]={line=0,column=3}, style={bold=true}}}}}`, ""},
		{"safe elsewhere", "select", `return {"one"}, {safe="two"}`, "no item"},
		{"safe input", "input", `return {safe="one"}`, "no item"},
		{"long label", "select", `return {"one"}, {label=("x"):rep(65)}`, "within 64"},
		{"long row", "select", `return {"one"}, {row=("x"):rep(1025)}`, "within 1024"},
		{"long hint", "select", `return {"one"}, {hint=("x"):rep(129)}`, "within 128"},
		{"body of input", "input", `return {body={lines={"one"}}}`, "only valid for ui.select"},
		{"long body", "select", `local lines={} for i=1,201 do lines[i]="x" end return {"one"}, {body={lines=lines}}`, "at most 200 lines"},
		{"body control", "select", `return {"one"}, {body={lines={"\027[31m"}}}`, "control"},
		{"body span", "select", `return {"one"}, {body={lines={"one"}, spans={{start={line=0,column=0}, ["end"]={line=0,column=4}, style={}}}}}`, "beyond its line"},
		{"view without text", "select", `return {{label="one", view={title="all"}}}, {}`, "view text"},
		{"unknown view field", "select", `return {{label="one", view={title="all", text="", more=1}}}, {}`, "unknown view field"},
		{"long views", "select", `local v={title="all", text=("x"):rep(600000)} return {{label="one", view=v}, {label="two", view=v}}, {}`, "exceed 1 mib"},
		{"view of a change and a text", "select", `return {{label="one", view={title="all", text="", change=true}}}, {}`, "not both"},
		{"edit of a change and a text", "select", `return {{label="one", edit={text="x", change=true}}}, {}`, "not both"},
		{"enter decides", "select", `return {{id="run", label="one"}}, {enter="run"}`, "no item with a view or an edit"},
		{"empty item field", "select", `return {{label="first", [""]="ignored"}}, {}`, `unknown item field: ""`},
	} {
		t.Run(test.name, func(t *testing.T) {
			L := lua.NewState()
			defer L.Close()
			if err := L.DoString(test.source); err != nil {
				t.Fatal(err)
			}
			dialog, err := parseDialog(L, test.kind)
			if test.want != "" {
				if err == nil || !strings.Contains(err.Error(), test.want) {
					t.Fatalf("error = %v, want %q", err, test.want)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if test.kind == "select" && (dialog.Items[1].ID != "target" || dialog.Items[1].Label != "界") {
				t.Fatalf("items = %#v", dialog.Items)
			}
			if test.name == "question" != dialog.OfCall() || dialog.OfCall() && (dialog.Items[1].View.Text != "a\tb\nc" || len(dialog.Body.Spans) != 1) {
				t.Fatalf("dialog = %#v", dialog)
			}
			if test.kind == "input" && dialog.Initial != "first\nsecond" {
				t.Fatalf("initial = %q", dialog.Initial)
			}
		})
	}
}
