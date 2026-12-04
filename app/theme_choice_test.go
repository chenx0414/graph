package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	gwtheme "graph/app/gwui/theme"
)

// A theme choice is a product setting: the window draws its tokens from it, and the
// console stores it so the next launch starts the way the user left it. The two are
// one behaviour, so it is checked as one: pick a mode, see the tokens change, read
// the document back the way the next launch would.
func TestChoosingAThemeChangesTheTokensAndIsStored(t *testing.T) {
	state := newSettingsState("http://127.0.0.1:1", "token")
	state.document = json.RawMessage(`{"piExtensionAutoUpdate":false}`)
	state.revision = 7

	for _, mode := range []themeMode{themeLight, themeDark, themeSystem} {
		state.chooseThemeMode(mode)
		if got := state.themeMode; got != mode {
			t.Fatalf("choosing %q stored %q", mode, got)
		}
		// What the window draws from: the tokens the mode resolves to.
		tokens := themeTokensFor(mode, false)
		switch mode {
		case themeLight:
			if tokens.Dark {
				t.Fatal("light mode resolved to dark tokens")
			}
		case themeDark:
			if !tokens.Dark {
				t.Fatal("dark mode resolved to light tokens")
			}
		case themeSystem:
			// System follows the appearance the caller passes in.
			if themeTokensFor(mode, true).Dark != true || themeTokensFor(mode, false).Dark != false {
				t.Fatal("system mode does not follow the appearance")
			}
		}
		// What the window actually draws with: applyTheme reads this, not the
		// settings page, so a mode that only reached the page would change nothing.
		if got := chosenThemeMode(); got != mode {
			t.Fatalf("the window draws mode %q after choosing %q", got, mode)
		}
		// What the next launch reads: the stored document.
		body := state.themeConfigBody()
		var envelope struct {
			ExpectedRevision int             `json:"expectedRevision"`
			Document         json.RawMessage `json:"document"`
		}
		if err := json.Unmarshal(body, &envelope); err != nil {
			t.Fatalf("theme body is not the config write the console accepts: %v (%s)", err, body)
		}
		if envelope.ExpectedRevision != 7 {
			t.Fatalf("the write carries revision %d, want 7", envelope.ExpectedRevision)
		}
		var document map[string]any
		if err := json.Unmarshal(envelope.Document, &document); err != nil {
			t.Fatalf("stored config does not parse: %v (%s)", err, envelope.Document)
		}
		if got, _ := document[themeConfigKey].(string); got != string(mode) {
			t.Fatalf("stored %s = %q, want %q", themeConfigKey, got, mode)
		}
	}
}

// A document without the key, and a document holding a value this build does not
// know, both start on system: a stored setting that cannot be honoured must not
// leave the window on an arbitrary theme.
func TestAnUnknownStoredThemeStartsOnSystem(t *testing.T) {
	for _, stored := range []string{``, `{}`, `{"theme":"solarized"}`, `{"theme":42}`} {
		state := newSettingsState("http://127.0.0.1:1", "token")
		state.document = json.RawMessage(stored)
		state.adoptThemeFromDocument()
		if state.themeMode != themeSystem {
			t.Fatalf("%q started on %q, want system", stored, state.themeMode)
		}
	}
}

// The mode name is the stored one; renaming it silently would strand every existing
// config on system.
func TestTheThemeKeyIsStable(t *testing.T) {
	if themeConfigKey != "theme" {
		t.Fatalf("the stored key is %q; changing it strands configs written by earlier builds", themeConfigKey)
	}
}

// Writing the config must not drop what was already in it: the document is edited,
// not replaced.
func TestChoosingAThemeKeepsTheRestOfTheDocument(t *testing.T) {
	state := newSettingsState("http://127.0.0.1:1", "token")
	state.document = json.RawMessage(`{"piExtensionAutoUpdate":false,"somethingElse":"kept"}`)
	state.chooseThemeMode(themeDark)

	var envelope struct {
		Document json.RawMessage `json:"document"`
	}
	if err := json.Unmarshal(state.themeConfigBody(), &envelope); err != nil {
		t.Fatalf("theme body does not parse: %v", err)
	}
	var document map[string]any
	if err := json.Unmarshal(envelope.Document, &document); err != nil {
		t.Fatalf("stored config does not parse: %v", err)
	}
	if document["somethingElse"] != "kept" {
		t.Fatalf("choosing a theme dropped another key: %v", document)
	}
	if document[themeConfigKey] != string(themeDark) {
		t.Fatalf("theme not stored beside the rest: %v", document)
	}
}

// The mode resolves through the tokens the window applies, not through a second
// copy of the mapping.
func TestThemeTokensComeFromTheExistingPalette(t *testing.T) {
	if got := themeTokensFor(themeLight, true); got.Background != gwtheme.Light().Background {
		t.Fatal("light mode does not use gwtheme.Light()")
	}
	if got := themeTokensFor(themeDark, false); got.Background != gwtheme.Dark().Background {
		t.Fatal("dark mode does not use gwtheme.Dark()")
	}
}

// A GUI that cannot write the console must still switch: the window keeps the choice
// for this session and says so, rather than drawing a theme it did not store.
func TestAFailedSaveStillSwitchesTheWindow(t *testing.T) {
	state := newSettingsState("http://127.0.0.1:1", "token")
	state.document = json.RawMessage(`{}`)
	state.saveTheme = func([]byte) error { return os.ErrPermission }
	state.chooseThemeMode(themeLight)
	if state.themeMode != themeLight {
		t.Fatalf("a failed save left the window on %q", state.themeMode)
	}
	if state.status == "" {
		t.Fatal("a failed save must say so; the user has to know it will not survive a restart")
	}
}

// The config file a restart reads is the console's, so the test writes and reads it
// through the same helper the app uses rather than a stand-in.
func TestTheStoredThemeIsWhatTheNextLaunchReads(t *testing.T) {
	path := filepath.Join(t.TempDir(), "graph.config.json")
	state := newSettingsState("http://127.0.0.1:1", "token")
	state.document = json.RawMessage(`{}`)
	state.saveTheme = func(body []byte) error { return os.WriteFile(path, body, 0o600) }
	state.chooseThemeMode(themeDark)

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("the theme was not written: %v", err)
	}
	var envelope struct {
		Document json.RawMessage `json:"document"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		t.Fatalf("written body does not parse: %v", err)
	}
	next := newSettingsState("http://127.0.0.1:1", "token")
	next.document = envelope.Document
	next.adoptThemeFromDocument()
	if next.themeMode != themeDark {
		t.Fatalf("the next launch read %q, want dark", next.themeMode)
	}
}

// Every write bumps the config revision, and the next write must carry the new one.
// Without this the second theme change is refused as a stale write: the window looks
// like it switched, and the file keeps the first choice.
func TestASecondThemeChangeWritesAgainWithTheNewRevision(t *testing.T) {
	type write struct {
		theme    string
		revision int
	}
	writes := []write{}
	consoleRevision := 3
	consoleDocument := json.RawMessage(`{"theme":"system"}`)
	state := newSettingsState("http://127.0.0.1:1", "token")
	state.document = consoleDocument
	state.revision = consoleRevision
	// load() talks to a console this test does not run, so it is replaced by reading
	// the same fields the fake console keeps.
	state.reload = func() {
		state.revision = consoleRevision
		state.document = consoleDocument
	}
	state.saveTheme = func(body []byte) error {
		var envelope struct {
			ExpectedRevision int             `json:"expectedRevision"`
			Document         json.RawMessage `json:"document"`
		}
		if err := json.Unmarshal(body, &envelope); err != nil {
			return err
		}
		var document map[string]any
		if err := json.Unmarshal(envelope.Document, &document); err != nil {
			return err
		}
		theme, _ := document[themeConfigKey].(string)
		writes = append(writes, write{theme: theme, revision: envelope.ExpectedRevision})
		// The console bumped its revision by writing. load() is what brings it back
		// into the settings state, so the fake console keeps it where load() reads.
		consoleRevision = envelope.ExpectedRevision + 1
		consoleDocument = envelope.Document
		return nil
	}

	state.chooseThemeMode(themeLight)
	state.chooseThemeMode(themeDark)

	if len(writes) != 2 {
		t.Fatalf("two choices made %d writes", len(writes))
	}
	if writes[0].revision != 3 || writes[0].theme != string(themeLight) {
		t.Fatalf("first write = %+v, want light at revision 3", writes[0])
	}
	if writes[1].revision != 4 || writes[1].theme != string(themeDark) {
		t.Fatalf("second write = %+v, want dark at revision 4: the first write's revision was not adopted", writes[1])
	}
}
