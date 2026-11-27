package main

import (
	"github.com/charmbracelet/huh"
	"github.com/charmbracelet/lipgloss"
)

// Colours are the dateo Design System tokens (project/tokens.json of the
// "dateo Design System" artifact), light and dark. Never hard-code a colour
// outside this file; see docs/developer/ui-design.md for how each token is used here.
func token(light, dark string) lipgloss.AdaptiveColor {
	return lipgloss.AdaptiveColor{Light: light, Dark: dark}
}

var (
	tFg           = token("#121823", "#e8ecf2") // fg: primary text and figures
	tFgMuted      = token("#465163", "#b3bdcb") // fg-muted: secondary text, inactive tabs
	tFgSubtle     = token("#5f6a7b", "#8d98aa") // fg-subtle: captions, units, timestamps
	tBorder       = token("#dbe0e7", "#283143") // border: card and table hairlines
	tBorderStrong = token("#aeb7c4", "#3e4a60") // border-strong: rules that must stay visible
	tBgSubtle     = token("#eef1f5", "#1a2130") // bg-subtle: table header, toolbar
	tBgSelected   = token("#e2ecfc", "#1b2c4b") // bg-selected: selected row, chosen option
	tBrand        = token("#1f5fd1", "#5c95f2") // brand: focus, selection, keys, primary action
	tBrandInk     = token("#ffffff", "#0a1222") // brand-ink: text on brand
	tBrandSoft    = token("#e5eefc", "#18294a") // brand-soft: selected chips, info
	tSuccess      = token("#1b7a44", "#4cc27f")
	tSuccessSoft  = token("#e4f4ea", "#123222")
	tWarning      = token("#9a5800", "#e5a740")
	tWarningSoft  = token("#fcf1dd", "#3a2a10")
	tDanger       = token("#c0302a", "#f2726a")
	tDangerSoft   = token("#fce9e7", "#3d1816")
	tNavBg        = token("#0f1724", "#090d15") // nav-bg: the frame, dark in both themes
	tNavFg        = token("#c5cedb", "#c5cedb")
	tNavFgActive  = token("#ffffff", "#ffffff")

	// chart-1 … chart-8: categories in a fixed order. Agents use them by number.
	tChart = []lipgloss.AdaptiveColor{
		token("#1f5fd1", "#5c95f2"), token("#0f9384", "#3cc7b4"), token("#d17b00", "#f0a536"),
		token("#b83d84", "#e27ab8"), token("#5a6fd6", "#8fa0f0"), token("#5c8a22", "#93c45a"),
		token("#c4573a", "#ee8c70"), token("#7b8798", "#9aa6b8"),
	}

	// Older names, kept so the screens read as before.
	cAccent = tBrand
	cOK     = tSuccess
	cWarn   = tWarning
	cErr    = tDanger
	cDim    = tFgSubtle
	cSel    = tBgSelected

	titleStyle  = lipgloss.NewStyle().Bold(true).Foreground(tFg)
	frameStyle  = lipgloss.NewStyle().Background(tNavBg).Foreground(tNavFg)
	frameTitle  = lipgloss.NewStyle().Background(tNavBg).Foreground(tNavFgActive).Bold(true)
	tabStyle    = lipgloss.NewStyle().Padding(0, 2).Foreground(tFgMuted)
	tabActive   = lipgloss.NewStyle().Padding(0, 2).Bold(true).Foreground(tFg).Underline(true)
	headerStyle = lipgloss.NewStyle().Bold(true).Foreground(tFgMuted)
	selStyle    = lipgloss.NewStyle().Background(tBgSelected)
	okStyle     = lipgloss.NewStyle().Foreground(tSuccess)
	warnStyle   = lipgloss.NewStyle().Foreground(tWarning)
	errStyle    = lipgloss.NewStyle().Foreground(tDanger)
	dimStyle    = lipgloss.NewStyle().Foreground(tFgSubtle)
	mutedStyle  = lipgloss.NewStyle().Foreground(tFgMuted)
	brandStyle  = lipgloss.NewStyle().Foreground(tBrand)
	boldStyle   = lipgloss.NewStyle().Bold(true).Foreground(tFg)
	panelStyle  = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(tBorderStrong).Padding(0, 1)
	helpStyle   = lipgloss.NewStyle().Foreground(tFgMuted)
	keyStyle    = lipgloss.NewStyle().Foreground(tBrand).Bold(true)

	// StatusBadge grounds: a state word on its -soft ground in the state colour.
	badgeInfo    = lipgloss.NewStyle().Background(tBrandSoft).Foreground(tBrand).Padding(0, 1)
	badgeSuccess = lipgloss.NewStyle().Background(tSuccessSoft).Foreground(tSuccess).Padding(0, 1)
	badgeWarning = lipgloss.NewStyle().Background(tWarningSoft).Foreground(tWarning).Padding(0, 1)
	badgeDanger  = lipgloss.NewStyle().Background(tDangerSoft).Foreground(tDanger).Padding(0, 1)
)

// huhTheme styles the setup guide with the same tokens.
func huhTheme() *huh.Theme {
	t := huh.ThemeBase()
	f := &t.Focused
	f.Base = f.Base.BorderForeground(tBrand)
	f.Title = f.Title.Foreground(tFg).Bold(true)
	f.NoteTitle = f.NoteTitle.Foreground(tFg).Bold(true).MarginBottom(1)
	f.Description = f.Description.Foreground(tFgMuted)
	f.ErrorIndicator = f.ErrorIndicator.Foreground(tDanger)
	f.ErrorMessage = f.ErrorMessage.Foreground(tDanger)
	f.SelectSelector = f.SelectSelector.Foreground(tBrand)
	f.NextIndicator = f.NextIndicator.Foreground(tBrand)
	f.PrevIndicator = f.PrevIndicator.Foreground(tBrand)
	f.Option = f.Option.Foreground(tFg)
	f.MultiSelectSelector = f.MultiSelectSelector.Foreground(tBrand)
	f.SelectedOption = f.SelectedOption.Foreground(tBrand)
	f.SelectedPrefix = f.SelectedPrefix.Foreground(tBrand)
	f.UnselectedOption = f.UnselectedOption.Foreground(tFg)
	f.UnselectedPrefix = f.UnselectedPrefix.Foreground(tFgSubtle)
	f.FocusedButton = f.FocusedButton.Foreground(tBrandInk).Background(tBrand)
	f.BlurredButton = f.BlurredButton.Foreground(tFg).Background(tBgSubtle)
	f.Next = f.FocusedButton
	f.TextInput.Cursor = f.TextInput.Cursor.Foreground(tBrand)
	f.TextInput.Placeholder = f.TextInput.Placeholder.Foreground(tFgSubtle)
	f.TextInput.Prompt = f.TextInput.Prompt.Foreground(tBrand)
	f.TextInput.Text = f.TextInput.Text.Foreground(tFg)
	t.Blurred = *f
	t.Blurred.Base = t.Blurred.Base.BorderStyle(lipgloss.HiddenBorder())
	t.Blurred.NextIndicator = lipgloss.NewStyle()
	t.Blurred.PrevIndicator = lipgloss.NewStyle()
	t.Help.ShortKey = t.Help.ShortKey.Foreground(tBrand)
	t.Help.ShortDesc = t.Help.ShortDesc.Foreground(tFgMuted)
	t.Help.ShortSeparator = t.Help.ShortSeparator.Foreground(tFgSubtle)
	t.Help.FullKey = t.Help.FullKey.Foreground(tBrand)
	t.Help.FullDesc = t.Help.FullDesc.Foreground(tFgMuted)
	return t
}
