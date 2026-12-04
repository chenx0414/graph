package main

import (
	"encoding/json"

	"github.com/egoist/mygo/ui"
	"graph/app/gwui/kit"
	gwtheme "graph/app/gwui/theme"
)

// themeConfigKey is the config document field the choice is stored under. It is
// part of the on-disk contract: every config already written carries it, so
// renaming it strands those configs on the default.
const themeConfigKey = "theme"

type themeMode string

const (
	themeSystem themeMode = "system"
	themeLight  themeMode = "light"
	themeDark   themeMode = "dark"
)

// themeModes is the order the control offers: following the system first, because
// that is what the window did before the choice existed.
var themeModes = []themeMode{themeSystem, themeLight, themeDark}

func themeModeLabel(mode themeMode) string {
	switch mode {
	case themeLight:
		return "浅色"
	case themeDark:
		return "深色"
	}
	return "跟随系统"
}

// themeTokensFor resolves a mode to the tokens the window draws. System follows the
// appearance it is handed, so a caller with no stored choice keeps the old
// behaviour exactly.
func themeTokensFor(mode themeMode, systemDark bool) gwtheme.Tokens {
	switch mode {
	case themeLight:
		return gwtheme.Light()
	case themeDark:
		return gwtheme.Dark()
	}
	return gwtheme.FromAppearance(systemDark)
}

// adoptThemeFromDocument reads the choice out of the config document. A document
// that is empty, unreadable, or holds a mode this build does not know starts on
// system: a stored setting that cannot be honoured must not leave the window on an
// arbitrary theme.
func (s *settingsState) adoptThemeFromDocument() {
	s.themeMode = themeSystem
	if len(s.document) == 0 {
		return
	}
	var document map[string]any
	if json.Unmarshal(s.document, &document) != nil {
		return
	}
	stored, _ := document[themeConfigKey].(string)
	for _, mode := range themeModes {
		if string(mode) == stored {
			s.themeMode = mode
			rememberThemeMode(mode)
			return
		}
	}
	rememberThemeMode(themeSystem)
}

// themeConfigBody is the write the console accepts: the whole document with the
// choice set, and the revision the write expects. Editing the document keeps every
// other key, so choosing a theme cannot drop a setting that lives beside it.
func (s *settingsState) themeConfigBody() []byte {
	document := map[string]any{}
	if len(s.document) > 0 {
		_ = json.Unmarshal(s.document, &document)
	}
	document[themeConfigKey] = string(s.themeMode)
	body, _ := json.Marshal(map[string]any{
		"expectedRevision": s.revision,
		"document":         document,
	})
	return body
}

// chooseThemeMode switches the window and stores the choice. The window switches
// even when the console refuses the write: the user asked for this theme now, and
// the status line says it will not survive a restart.
func (s *settingsState) chooseThemeMode(mode themeMode) {
	s.themeMode = mode
	// The window draws from this, not from the settings page: a mode that only
	// reached the page would change nothing until the next reload.
	rememberThemeMode(mode)
	if err := s.saveTheme(s.themeConfigBody()); err != nil {
		s.status = "主题已切换，但没能保存：" + err.Error() + "（重启后会回到原来的主题）"
		s.frame()
		return
	}
	s.status = ""
	// The write bumped the config revision. Reading it back is what lets the next
	// change carry the revision the console now holds; without it every change after
	// the first is refused as a stale write and the file keeps the first choice.
	if s.reload != nil {
		s.reload()
	} else {
		s.load()
	}
	s.frame()
}

// themeChoice renders the three modes as one focusable row, the way the auto-update
// switch renders its state. The selected one is filled, so the choice reads without
// a legend, and each option carries the accessible name "主题 <label>" so a witness
// can drive the exact one.
func (s *settingsState) themeChoice(ctx *ui.Context) {
	t := gwtheme.Of(ctx)
	row := ui.Row(ctx).Height(ctx.Theme().Space(5)).Radius(t.Radius.Sm).Gap(4).AlignItems(ui.Center)
	row.Children(func() {
		for _, mode := range themeModes {
			option := mode
			selected := s.themeMode == option
			chip := ui.Row(ctx).Height(ctx.Theme().Space(5)).PaddingX(8).Radius(t.Radius.Sm).
				AlignItems(ui.Center).Focusable().Label("主题 " + themeModeLabel(option))
			if selected {
				chip.Background(t.Primary)
			} else {
				chip.Background(t.Hover)
			}
			chip.OnClick(func() { onUI(s.window, func() { s.chooseThemeMode(option) }) })
			chip.Children(func() {
				color := t.Foreground
				if selected {
					color = t.PrimaryText
				}
				kit.Text(ctx, themeModeLabel(option), t.Text.Xs).TextColor(color).SingleLine()
			})
		}
	})
}
