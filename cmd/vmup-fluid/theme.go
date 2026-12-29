//go:build !linux || desktop

package main

import (
	"image/color"

	"github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/skins"
	"github.com/wailsapp/wails/v3/pkg/fluidui/window"
)

// The design tokens. docs/design/desktop.md explains them; keep the two in step.

// Spacing is a 4 pixel scale.
const (
	space1 = 4.0
	space2 = 8.0
	space3 = 12.0
	space4 = 16.0
	space5 = 20.0
	space6 = 24.0
	space8 = 32.0
)

// Type sizes. Weight 600 is for names and titles, 500 for controls.
const (
	textSmall = 12.0
	textBody  = 13.0
	textTitle = 15.0
	textLarge = 20.0
)

const (
	radiusCard    = 10.0
	radiusRow     = 6.0
	headerHeight  = 52.0
	stripHeight   = 36.0
	sidebarWidth  = 236.0
	sidebarNarrow = 208.0
	pageWidth     = 920.0  // the widest a page's content gets
	widePage      = 1320.0 // the same where there are three columns
	formWidth     = 640.0
	bannerHeight  = 44.0
	terminalFrom  = 300.0 // the least height that is worth a terminal below the overview

	// Widths of the window at which the layout changes.
	compactBelow = 900
	wideFrom     = 1360
)

// palette is the colours a theme of the toolkit has no place for. Each is
// legible as text on the page, on a card and on the sidebar.
type palette struct {
	dark                      bool
	ok, warn, bad, dim        color.NRGBA
	okWash, warnWash          color.NRGBA // behind a banner
	badWash, infoWash         color.NRGBA
	disabledFill, disabledInk color.NRGBA
}

var (
	lightPalette = palette{
		ok: rgb(0x1f7a4a), warn: rgb(0x8a5600), bad: rgb(0xb3261e), dim: rgb(0x62626f),
		okWash: rgb(0xe6f2ea), warnWash: rgb(0xf9efdc), badWash: rgb(0xfbe9e7), infoWash: rgb(0xeee8f5),
		disabledFill: rgb(0xeceae3), disabledInk: rgb(0x9b9a9f),
	}
	darkPalette = palette{
		dark: true,
		ok:   rgb(0x63c995), warn: rgb(0xe8b45a), bad: rgb(0xf28b82), dim: rgb(0xa9a9ba),
		okWash: rgb(0x26392f), warnWash: rgb(0x40372a), badWash: rgb(0x452d30), infoWash: rgb(0x33334d),
		disabledFill: rgb(0x2c2c35), disabledInk: rgb(0x71717f),
	}
)

// terminal is the colours of the terminals: the card's background, and sixteen
// that can be read on it.
func (p palette) terminal() fluidui.TerminalTheme {
	if p.dark {
		return fluidui.TerminalTheme{Background: rgb(0x1a1a20), Foreground: rgb(0xe6e6ee), Cursor: rgb(0xa3a3f5), ANSI: [16]color.NRGBA{
			rgb(0x3a3a46), rgb(0xf28b82), rgb(0x63c995), rgb(0xe8b45a), rgb(0x8ab4f8), rgb(0xc9a0f0), rgb(0x6fcfd6), rgb(0xd0d0da),
			rgb(0x85859a), rgb(0xffa8a1), rgb(0x8be0b2), rgb(0xffd080), rgb(0xadcbff), rgb(0xdcbcff), rgb(0x9be4ea), rgb(0xffffff),
		}}
	}
	return fluidui.TerminalTheme{Background: rgb(0xffffff), Foreground: rgb(0x2b2b3a), Cursor: rgb(0x542f83), ANSI: [16]color.NRGBA{
		rgb(0x2b2b3a), rgb(0xb3261e), rgb(0x1f7a4a), rgb(0x8a5600), rgb(0x2456b8), rgb(0x7b3aa8), rgb(0x0b6e78), rgb(0x6a6a76),
		rgb(0x62626f), rgb(0xc9372e), rgb(0x23814f), rgb(0x966000), rgb(0x2f66cf), rgb(0x8d49bd), rgb(0x0f7884), rgb(0x55555f),
	}}
}

func rgb(v uint32) color.NRGBA { return fluidui.RGB(v) }

func paletteFor(t fluidui.Theme) palette {
	if t.Dark {
		return darkPalette
	}
	return lightPalette
}

// look is vmup's own: the purple of its logo on warm greys, on the toolkit's
// Borealis widgets.
func look() skins.Family {
	base, _ := skins.Lookup(skins.Borealis)

	l := base.Light
	l.Background, l.Foreground = rgb(0xf8f7f4), rgb(0x2b2b3a)
	l.Card, l.CardForeground = rgb(0xffffff), l.Foreground
	l.Popover, l.PopoverForeground = rgb(0xffffff), l.Foreground
	l.Primary, l.PrimaryForeground = rgb(0x542f83), rgb(0xffffff)
	l.Secondary, l.SecondaryForeground = rgb(0xeceae2), l.Foreground
	l.Muted, l.MutedForeground = rgb(0xf0eee7), rgb(0x62626f)
	l.Accent, l.AccentForeground = rgb(0xe6def0), rgb(0x42246a)
	l.Destructive, l.DestructiveForeground = rgb(0xb3261e), rgb(0xffffff)
	l.Border, l.Input, l.Ring = rgb(0xdedbd0), rgb(0xb9b5a8), rgb(0x7d55b3)
	l.Sidebar, l.SidebarForeground, l.SidebarBorder = rgb(0xefede6), l.Foreground, rgb(0xdedbd0)

	d := base.Dark
	d.Background, d.Foreground = rgb(0x26262e), rgb(0xececf2)
	d.Card, d.CardForeground = rgb(0x2f2f38), d.Foreground
	d.Popover, d.PopoverForeground = rgb(0x383843), d.Foreground
	d.Primary, d.PrimaryForeground = rgb(0x6464cf), rgb(0xffffff)
	d.Secondary, d.SecondaryForeground = rgb(0x3a3a46), d.Foreground
	d.Muted, d.MutedForeground = rgb(0x33333d), rgb(0xa9a9ba)
	d.Accent, d.AccentForeground = rgb(0x3a385e), rgb(0xe2e2ff)
	d.Destructive, d.DestructiveForeground = rgb(0xf28b82), rgb(0x2a1513)
	d.Border, d.Input, d.Ring = rgb(0x454552), rgb(0x6a6a7c), rgb(0xa3a3f5)
	d.Sidebar, d.SidebarForeground, d.SidebarBorder = rgb(0x1f1f26), d.Foreground, rgb(0x383843)

	for _, t := range []*fluidui.Theme{&l, &d} {
		t.SidebarAccent, t.SidebarAccentForeground = t.Accent, t.AccentForeground
		t.SidebarPrimary, t.SidebarPrimaryForeground, t.SidebarRing = t.Primary, t.PrimaryForeground, t.Ring
	}
	return skins.Family{Name: "vmup", Skin: skin{base.Skin}, Light: l, Dark: d}
}

// skin is Borealis but for two things. Buttons that cannot be used lose their
// colour, edge and shadow, so that they are not taken for ones that can. And the
// edge of outline buttons is as clear as that of the inputs.
type skin struct{ fluidui.Skin }

func (s skin) PaintControl(r *fluidui.Renderer, w *fluidui.Widget, st fluidui.ControlState) bool {
	if w.Kind != fluidui.ButtonKind || w.PaintControl != nil {
		return s.Skin.PaintControl(r, w, st)
	}
	if !st.Disabled {
		done := s.Skin.PaintControl(r, w, st)
		if done && w.Variant == fluidui.Outline && !st.Focused { // an edge that can be seen in the dark too
			r.Border(w.Bounds, r.Theme.Corner(fluidui.RadiusMD), 1, r.Theme.Input)
		}
		return done
	}
	p := paletteFor(r.Theme)
	if w.Variant != fluidui.Ghost && w.Variant != fluidui.Link {
		r.Fill(w.Bounds, r.Theme.Corner(fluidui.RadiusMD), p.disabledFill)
	}
	b := w.Bounds
	b.X, b.W = b.X+8, max(0, b.W-16)
	r.DrawControlLabel(b, w, fluidui.TextProps{Size: textBody, Weight: 500}, p.disabledInk)
	return true
}

// The skin interface does not carry these two of Borealis's.

func (skin) PaintsOnlyFromArguments() {}

func (skin) OwnsSelectionIndicator(kind fluidui.Kind) bool {
	return kind == fluidui.TabKind || kind == fluidui.ToggleGroupKind
}

// themeModes are what the user can choose; the first follows the desktop.
var themeModes = []string{"system", "light", "dark"}

// theming keeps the window's theme: the desktop's, or the one the user chose.
type theming struct {
	view  *window.View
	mode  string
	prefs fluidui.SystemPreferences
}

func newTheming(v *window.View, mode string) *theming {
	t := &theming{view: v, mode: mode}
	v.OnSystemPreferences = func(p fluidui.SystemPreferences) { t.prefs = p; t.apply() }
	t.apply()
	return t
}

func (t *theming) apply() {
	p, family := t.prefs, look()
	if t.mode == "light" || t.mode == "dark" {
		p.Dark, p.Known = t.mode == "dark", p.Known|fluidui.PreferenceColorScheme
	}
	t.view.Theme = fluidui.PreferenceTheme(family.Light, family.Dark, p, fluidui.PreferenceColorScheme|fluidui.PreferenceHighContrast)
}
