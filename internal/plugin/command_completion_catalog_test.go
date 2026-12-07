package plugin

import "testing"

// TestNativeCompletionChecksCurrentCatalog independently rejects valid envelopes after exact claims change.
func TestNativeCompletionChecksCurrentCatalog(t *testing.T) {
	for _, state := range []string{"alias stolen", "literal shadow", "completer removed", "bang disabled", "owner retired"} {
		t.Run(state, func(t *testing.T) {
			e, _, request := nativeCompletionFixture(t)
			request.Completion.Binding.LookupName = "Short"
			line, bang := "/Short café", false
			if state == "bang disabled" || state == "literal shadow" {
				line, bang = "/Short! café", true
			}
			query, err := NewCompletionQuery(request.Completion.Binding, line, len(line), "slash", bang)
			if err != nil {
				t.Fatal(err)
			}
			request.Completion.Query = query
			if err := request.Completion.Validate(); err != nil {
				t.Fatalf("original envelope is malformed: %v", err)
			}

			switch state {
			case "literal shadow":
				if err := e.L.DoString(`
wraith.commands.create("literal", function() end, "literal alias", {
	aliases = { "Short!" },
})
`); err != nil {
					t.Fatal(err)
				}
				base, ok := e.manifest.LookupCommand("Short")
				if !ok || base.Binding != request.Completion.Binding || base.Complete != request.Completion.Callback {
					t.Fatal("literal shadow changed the base alias definition")
				}
			case "alias stolen":
				if err := e.L.DoString(`
wraith.commands.create("thief", function() end, "new alias claimant", {
	aliases = { "Short" },
	replace = true,
})
`); err != nil {
					t.Fatal(err)
				}
				canonical, ok := e.manifest.LookupCommand("probe")
				if !ok || canonical.Binding.Callback != request.Completion.Binding.Callback || canonical.Complete != request.Completion.Callback {
					t.Fatal("alias theft fixture also replaced the canonical definition")
				}
			case "completer removed":
				if err := e.L.DoString(`
wraith.commands.create("probe", function() end, "ordinary replacement", {
	aliases = { "Short" },
	replace = true,
})
`); err != nil {
					t.Fatal(err)
				}
			case "bang disabled":
				command := e.commandLayers["probe"][0].command
				command.Bang = false
				e.setOwnedCommand(command)
			case "owner retired":
				e.surfaces.RevokeOwner(request.Binding.Owner)
			}

			// a fresh receiver represents this accepted catalog, without claiming a publication transition.
			r := deferredActor(t, e)
			rejectCompletionRequest(t, r, request)
		})
	}
}

// TestNativeCompletionHonorsLiteralBangPrecedence denies an optional-bang interpretation of an exact literal token.
func TestNativeCompletionHonorsLiteralBangPrecedence(t *testing.T) {
	_, r, request := nativeCompletionFixture(t)
	request.Completion.Binding.LookupName = "Probe"
	query, err := NewCompletionQuery(request.Completion.Binding, "/Probe! value", len("/Probe! value"), "slash", true)
	if err != nil {
		t.Fatal(err)
	}
	request.Completion.Query = query
	if err := request.Completion.Validate(); err != nil {
		t.Fatalf("alternate query shape unexpectedly rejected: %v", err)
	}
	rejectCompletionRequest(t, r, request)
}

// TestNativeCompletionRequiresSeparateCompleter refuses ordinary commands even with an otherwise valid envelope.
func TestNativeCompletionRequiresSeparateCompleter(t *testing.T) {
	_, r, request := nativeCompletionFixture(t)
	entry, ok := r.manifest.LookupCommand("ordinary")
	if !ok || entry.Complete != "" {
		t.Fatal("ordinary command fixture acquired a completer")
	}
	query, err := NewCompletionQuery(entry.Binding, "/ordinary value", len("/ordinary value"), "slash", false)
	if err != nil {
		t.Fatal(err)
	}
	request.Completion.Binding = entry.Binding
	request.Completion.Callback = entry.Binding.Callback
	request.Completion.Query = query
	request.Binding.Name = "ordinary"
	request.Binding.Callback = entry.Binding.Callback
	if err := request.Completion.Validate(); err != nil {
		t.Fatalf("ordinary envelope shape is malformed: %v", err)
	}
	rejectCompletionRequest(t, r, request)
}
