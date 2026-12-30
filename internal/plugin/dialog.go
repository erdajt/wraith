package plugin

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"unicode"
	"unicode/utf8"

	lua "github.com/yuin/gopher-lua"
)

// DialogItem retains selection identity independently of its filtered display position. choosing one with a view shows
// that text and answers nothing, one with an edit opens that text in the editor and answers with what was made of it.
// either may name the change of the call in place of a text.
type DialogItem struct {
	ID     string      `json:"id"`
	Label  string      `json:"label"`
	Detail string      `json:"detail,omitempty"`
	View   *DialogView `json:"view,omitempty"`
	Edit   *DialogEdit `json:"edit,omitempty"`
}

// DialogEdit is a text the user can edit instead of choosing.
type DialogEdit struct {
	EditText
	Change bool `json:"change"`
}

// DialogView is a text the user can read in full before choosing.
type DialogView struct {
	Title  string `json:"title"`
	Text   string `json:"text"`
	Change bool   `json:"change"`
}

// DialogBody is what a choice is about, shown above the items.
type DialogBody struct {
	Lines []string      `json:"lines"`
	Spans []SurfaceSpan `json:"spans"`
}

// Dialog describes an owned select or input request without retaining Lua values in the UI. the last fields are for one
// inside a call, which waits for the user: Label names it while it waits, Row is its line when it opens only on demand,
// Safe the item it starts on when it opens by itself, Enter the one a key on the line chooses at once, Hint what the
// keys do and Body what the choice is about.
type Dialog struct {
	Invocation       string
	ID, Owner, Lease string
	Kind, Title      string
	Initial          string
	Items            []DialogItem
	Label, Row, Safe string
	Enter            string
	Hint             string
	Body             DialogBody
}

// OfCall reports whether a dialog names something only one inside a call has.
func (d Dialog) OfCall() bool {
	return d.Label+d.Row+d.Safe+d.Enter+d.Hint != "" || len(d.Body.Lines) > 0 || slices.ContainsFunc(d.Items, func(i DialogItem) bool { return i.View != nil || i.Edit != nil })
}

// OfChange reports whether a dialog shows or edits the change of its call.
func (d Dialog) OfChange() bool {
	return d.EditsChange() || slices.ContainsFunc(d.Items, func(i DialogItem) bool { return i.View != nil && i.View.Change })
}

// EditsChange reports whether a dialog lets the user edit the change of its call.
func (d Dialog) EditsChange() bool {
	return slices.ContainsFunc(d.Items, func(i DialogItem) bool { return i.Edit != nil && i.Edit.Change })
}

// dialogText rejects terminal controls before values enter an interactive frame.
func dialogText(value lua.LValue, name string, limit int, multiline bool) (string, error) {
	text, ok := value.(lua.LString)
	if !ok || len(text) > limit || !utf8.ValidString(string(text)) {
		return "", fmt.Errorf("%s requires utf-8 text within %d bytes", name, limit)
	}
	for _, r := range string(text) {
		if unicode.IsControl(r) && !(multiline && (r == '\n' || r == '\t')) {
			return "", fmt.Errorf("%s contains a control character", name)
		}
	}
	return string(text), nil
}

// parseDialog detaches bounded options and stable select items from the calling VM.
func parseDialog(L *lua.LState, kind string) (Dialog, error) {
	dialog := Dialog{Kind: kind, Title: "select"}
	index := 1
	if kind == "select" {
		items := L.CheckTable(1)
		if items.Len() > 1024 {
			return dialog, errors.New("ui.select accepts at most 1024 items")
		}
		seen := map[string]bool{}
		bytes, viewed := 0, 0
		for i := 1; i <= items.Len(); i++ {
			item := DialogItem{ID: strconv.Itoa(i)}
			value := items.RawGetInt(i)
			if fields, ok := value.(*lua.LTable); ok {
				var invalid error
				fields.ForEach(func(key, _ lua.LValue) {
					if key != lua.LString("id") && key != lua.LString("label") && key != lua.LString("detail") && key != lua.LString("view") && key != lua.LString("edit") {
						invalid = fmt.Errorf("unknown item field: %q", key.String())
					}
				})
				if invalid != nil {
					return dialog, invalid
				}
				value = fields.RawGetString("label")
				if id := fields.RawGetString("id"); id != lua.LNil {
					var err error
					item.ID, err = dialogText(id, "item id", 256, false)
					if err != nil || item.ID == "" {
						return dialog, errors.New("item id requires nonempty text within 256 bytes")
					}
				}
				if detail := fields.RawGetString("detail"); detail != lua.LNil {
					var err error
					item.Detail, err = dialogText(detail, "item detail", 4096, false)
					if err != nil {
						return dialog, err
					}
				}
				if view := fields.RawGetString("view"); view != lua.LNil {
					var err error
					if item.View, err = parseDialogView(view); err != nil {
						return dialog, err
					}
					viewed += len(item.View.Text)
				}
				if edit := fields.RawGetString("edit"); edit != lua.LNil {
					item.Edit = &DialogEdit{}
					decodeTypedValue(L, edit, item.Edit)
					if err := item.Edit.Validate(); err != nil {
						return dialog, err
					}
					if item.Edit.Change && item.Edit.EditText != (EditText{}) {
						return dialog, errors.New("an edit takes a text or change, not both")
					}
					if item.View != nil {
						return dialog, errors.New("an item is viewed or edited, not both")
					}
					viewed += len(item.Edit.Text)
				}
				if viewed > 1<<20 {
					return dialog, errors.New("the texts to view and edit of ui.select exceed 1 mib")
				}
			}
			var err error
			item.Label, err = dialogText(value, "item label", 4096, false)
			if err != nil {
				return dialog, err
			}
			if seen[item.ID] {
				return dialog, fmt.Errorf("duplicate item id: %s", item.ID)
			}
			seen[item.ID] = true
			bytes += len(item.ID) + len(item.Label) + len(item.Detail)
			if bytes > 256<<10 {
				return dialog, errors.New("ui.select items exceed 256 kib")
			}
			dialog.Items = append(dialog.Items, item)
		}
		count := 0
		items.ForEach(func(_, _ lua.LValue) { count++ })
		if count != len(dialog.Items) {
			return dialog, errors.New("ui.select items must be a consecutive array")
		}
		index = 2
	} else {
		dialog.Title = "input"
	}

	opts := L.CheckTable(index)
	var failure error
	opts.ForEach(func(key, value lua.LValue) {
		if failure != nil {
			return
		}
		switch key.String() {
		case "title":
			dialog.Title, failure = dialogText(value, "dialog title", 256, false)
		case "initial":
			if kind != "input" {
				failure = errors.New("initial is only valid for ui.input")
				return
			}
			dialog.Initial, failure = dialogText(value, "initial input", 64<<10, true)
		case "hint":
			dialog.Hint, failure = dialogText(value, "dialog hint", 128, false)
		case "body":
			if kind != "select" {
				failure = errors.New("body is only valid for ui.select")
				return
			}
			dialog.Body, failure = parseDialogBody(L, value)
		case "label":
			dialog.Label, failure = dialogText(value, "dialog label", 64, false)
		case "row":
			dialog.Row, failure = dialogText(value, "dialog row", 1024, false)
		case "safe":
			dialog.Safe, failure = dialogText(value, "safe item id", 256, false)
			if failure == nil && !slices.ContainsFunc(dialog.Items, func(i DialogItem) bool { return i.ID == dialog.Safe }) {
				failure = errors.New("safe names no item of the dialog")
			}
		case "enter":
			dialog.Enter, failure = dialogText(value, "enter item id", 256, false)
			if failure == nil && !slices.ContainsFunc(dialog.Items, func(i DialogItem) bool { return i.ID == dialog.Enter && (i.View != nil || i.Edit != nil) }) {
				failure = errors.New("enter names no item with a view or an edit")
			}
		default:
			failure = fmt.Errorf("unknown dialog option: %s", key.String())
		}
	})
	return dialog, failure
}

// parseDialogView reads the text an item shows.
func parseDialogView(value lua.LValue) (*DialogView, error) {
	fields, ok := value.(*lua.LTable)
	if !ok {
		return nil, errors.New("item view must be a table with title and text or change")
	}
	var invalid error
	fields.ForEach(func(key, _ lua.LValue) {
		if key != lua.LString("title") && key != lua.LString("text") && key != lua.LString("change") {
			invalid = fmt.Errorf("unknown view field: %q", key.String())
		}
	})
	if invalid != nil {
		return nil, invalid
	}
	title, err := dialogText(fields.RawGetString("title"), "view title", 256, false)
	if err != nil {
		return nil, err
	}
	if fields.RawGetString("change") == lua.LTrue && fields.RawGetString("text") == lua.LNil {
		return &DialogView{Title: title, Change: true}, nil
	}
	text, err := dialogText(fields.RawGetString("text"), "view text", 1<<20, true)
	if err == nil && fields.RawGetString("change") != lua.LNil {
		err = errors.New("a view takes a text or change = true, not both")
	}
	return &DialogView{Title: title, Text: text}, err
}

// parseDialogBody reads styled lines under the limits of a region.
func parseDialogBody(L *lua.LState, value lua.LValue) (DialogBody, error) {
	var body DialogBody
	if value.Type() != lua.LTTable {
		return body, errors.New("body must be a table with lines and spans")
	}
	decodeTypedValue(L, value, &body)
	if len(body.Lines) > 200 {
		return body, errors.New("body takes at most 200 lines")
	}
	if _, err := validateSurfaceLines(body.Lines, 256<<10); err != nil {
		return body, err
	}
	return body, validateSurfaceSpans(body.Lines, body.Spans)
}
