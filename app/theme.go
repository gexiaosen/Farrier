// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Farrier's colours, type, spacing, radius and motion come from the resolved
// Lucent UI tokens in app/tokens.resolved.json via app/lucent_tokens_gen.go.
// Component code consumes the roles below instead of copying raw values.

var (
	cAirBase      = s.LightDark(lucentLight.AirBase, lucentDark.AirBase)
	cAirIce       = s.LightDark(lucentLight.AirIce, lucentDark.AirIce)
	cAirWarm      = s.LightDark(lucentLight.AirWarm, lucentDark.AirWarm)
	cAirMint      = s.LightDark(lucentLight.AirMint, lucentDark.AirMint)
	cSurface      = s.LightDark(lucentLight.SurfaceContent, lucentDark.SurfaceContent)
	cSurfaceSoft  = s.LightDark(lucentLight.SurfaceRaised, lucentDark.SurfaceRaised)
	cOverlay      = s.LightDark(lucentLight.SurfaceOverlay, lucentDark.SurfaceOverlay)
	cInkPrimary   = s.LightDark(lucentLight.InkPrimary, lucentDark.InkPrimary)
	cInkSecondary = s.LightDark(lucentLight.InkSecondary, lucentDark.InkSecondary)
	cInkTertiary  = s.LightDark(lucentLight.InkTertiary, lucentDark.InkTertiary)
	cHairline     = s.LightDark(lucentLight.LineHairline, lucentDark.LineHairline)
	cStroke       = s.LightDark(lucentLight.LineStroke, lucentDark.LineStroke)
	cBrandText    = s.LightDark(lucentLight.BrandText, lucentDark.BrandText)
	cBrandFill    = s.LightDark(lucentLight.BrandFill, lucentDark.BrandFill)
	cBrandOnFill  = s.LightDark(lucentLight.BrandOnFill, lucentDark.BrandOnFill)
	// The selection lens uses the brand roles (iris in light, lavender in
	// dark) instead of the core near-black selection fill, so a selected row
	// reads as part of Farrier's identity; brand.fill/onFill is
	// contrast-audited in both themes.
	cSelFill      = s.LightDark(lucentLight.BrandFill, lucentDark.BrandFill)
	cSelOnFill    = s.LightDark(lucentLight.BrandOnFill, lucentDark.BrandOnFill)
	cHover        = s.LightDark(lucentLight.ControlHover, lucentDark.ControlHover)
	cPressed      = s.LightDark(lucentLight.ControlPressed, lucentDark.ControlPressed)
	cDisabledFill = s.LightDark(lucentLight.ControlDisabledFill, lucentDark.ControlDisabledFill)
	cDisabledText = s.LightDark(lucentLight.ControlDisabledText, lucentDark.ControlDisabledText)
	cPositive     = s.LightDark(lucentLight.Positive, lucentDark.Positive)
	cPositiveFill = s.LightDark(lucentLight.PositiveFill, lucentDark.PositiveFill)
	cPositiveOn   = s.LightDark(lucentLight.PositiveOnFill, lucentDark.PositiveOnFill)
	cNegative     = s.LightDark(lucentLight.Negative, lucentDark.Negative)
	cNegativeFill = s.LightDark(lucentLight.NegativeFill, lucentDark.NegativeFill)
	cNegativeOn   = s.LightDark(lucentLight.NegativeOnFill, lucentDark.NegativeOnFill)
	cWarning      = s.LightDark(lucentLight.Warning, lucentDark.Warning)
	cWarningFill  = s.LightDark(lucentLight.WarningFill, lucentDark.WarningFill)
	cWarningOn    = s.LightDark(lucentLight.WarningOnFill, lucentDark.WarningOnFill)
	cInfo         = s.LightDark(lucentLight.Info, lucentDark.Info)
	cInfoFill     = s.LightDark(lucentLight.InfoFill, lucentDark.InfoFill)
	cInfoOn       = s.LightDark(lucentLight.InfoOnFill, lucentDark.InfoOnFill)
	cShadow       = s.LightDark(lucentLight.Shadow, lucentDark.Shadow)
	cBrandHover   = s.LightDark(brandHover(lucentLight, false), brandHover(lucentDark, true))
	cBrandPressed = s.LightDark(brandPressed(lucentLight, false), brandPressed(lucentDark, true))
)

func brandHover(c lucentColorSet, dark bool) s.Color {
	if dark {
		return c.BrandFill.Mix(s.Hex("#FFFFFF"), 0.14)
	}
	return c.BrandFill.Mix(s.Hex("#000000"), 0.10)
}

func brandPressed(c lucentColorSet, dark bool) s.Color {
	if dark {
		return c.BrandFill.Mix(s.Hex("#000000"), 0.12)
	}
	return c.BrandFill.Mix(s.Hex("#000000"), 0.22)
}

// lucentThemes maps the Lucent token roles onto MyGo's window theme. It is the
// only bridge between the token roles and the built-in controls (search field,
// spinner, progress bar, markdown, menus).
func lucentThemes() (light, dark *ui.Theme) {
	return lucentTheme(false), lucentTheme(true)
}

func lucentTheme(dark bool) *ui.Theme {
	c := lucentLight
	base := ui.LightTheme()
	if dark {
		c = lucentDark
		base = ui.DarkTheme()
	}
	t := *base
	t.Background = c.AirBase
	t.Surface = c.SurfaceRaised
	t.SurfaceHover = c.ControlHover
	t.SurfacePressed = c.ControlPressed
	t.Border = c.LineHairline
	t.BorderStrong = c.LineStroke
	t.Text = c.InkPrimary
	t.TextMuted = c.InkSecondary
	t.Accent = c.BrandFill
	t.AccentHover = brandHover(c, dark)
	t.AccentPressed = brandPressed(c, dark)
	t.AccentText = c.BrandOnFill
	t.InactiveAccent = c.InkSecondary
	t.Danger = c.Negative
	t.Warning = c.Warning
	t.Success = c.Positive
	t.Selection = c.BrandFill.Alpha(0.22)
	t.Focus = c.FocusRing
	t.FocusRingWidth = 2
	t.FocusRingOffset = 2
	t.Scrollbar = c.InkSecondary.Alpha(0.35)
	t.Radius = 10
	t.FontSize = lucentType.Body
	t.Spacing = 4
	t.DisabledOpacity = 0.64
	return &t
}

// Motion roles. Durations come from the resolved motion tokens; the springs
// are Farrier's own curves for the five Lucent motion meanings.
var (
	transPress  = &ui.Transition{Animation: ui.Animation{Duration: time.Duration(lucentMotionMs.PressMs) * time.Millisecond, Ease: ui.EaseOut}}
	transHover  = &ui.Transition{Animation: ui.Animation{Duration: time.Duration(lucentMotionMs.HoverMs) * time.Millisecond, Ease: ui.EaseOut}, Colors: true}
	transColors = &ui.Transition{Animation: ui.Animation{Duration: 180 * time.Millisecond, Ease: ui.EaseOut}, Colors: true}
	transRow    = &ui.Transition{Animation: ui.Animation{Duration: 180 * time.Millisecond, Ease: ui.EaseOut}, Colors: true}
	transLens   = ui.Animation{Spring: ui.SpringOptions{Duration: 280 * time.Millisecond, Bounce: 0.14}}
	animValue   = ui.Animation{Spring: ui.SpringOptions{Duration: 300 * time.Millisecond, Bounce: 0.10}}
	animHero    = ui.Animation{Spring: ui.SpringOptions{Duration: 420 * time.Millisecond, Bounce: 0.05}}

	contentNumeric = ui.ContentTransition{Numeric: true, Animation: animValue}
	contentHero    = ui.ContentTransition{Morph: true, Animation: animHero}

	// detailTitleMatch keeps the inspector's hero title as one identity while
	// the selection changes: the new title morphs from where the old one was.
	detailTitleTransition = &ui.Transition{Animation: animHero, Colors: true, Match: "detail-title"}
)

// Air layer: a soft multi-stop background with three bounded glows. Painted
// once; nothing in the Air layer animates continuously except the hero
// metric's local ambience.
var (
	airGradient = ui.LinearGradient{Angle: 135, Oklab: true, Stops: []ui.GradientStop{
		{Color: cAirBase, At: 0},
		{Color: cAirIce, At: 0.46},
		{Color: cAirMint, At: 1},
	}}
	airWarmGlow = ui.RadialGradient{Stops: []ui.GradientStop{
		{Color: cAirWarm.Alpha(0.90), At: 0},
		{Color: cAirWarm.Alpha(0), At: 1},
	}}
	airIceGlow = ui.RadialGradient{Stops: []ui.GradientStop{
		{Color: cAirIce.Alpha(0.95), At: 0},
		{Color: cAirIce.Alpha(0), At: 1},
	}}
	airMintGlow = ui.RadialGradient{Stops: []ui.GradientStop{
		{Color: cAirMint.Alpha(0.85), At: 0},
		{Color: cAirMint.Alpha(0), At: 1},
	}}
	// The hero card is painted edge to edge with two full-bleed washes: a
	// horizontal brand tint and a radial halo anchored near the top-right.
	// Both fade to zero before reaching their layer bounds, so there is no
	// visible rectangular seam in either theme.
	heroWash = ui.LinearGradient{Angle: 90, Oklab: true, Stops: []ui.GradientStop{
		{Color: cBrandFill.Alpha(0), At: 0.28},
		{Color: cBrandFill.Alpha(0.035), At: 0.68},
		{Color: cBrandFill.Alpha(0.07), At: 1},
	}}
	heroHalo = ui.RadialGradient{Center: ui.Point{X: 0.86, Y: 0.18}, Radius: 215, Oklab: true, Stops: []ui.GradientStop{
		{Color: cBrandFill.Alpha(0.12), At: 0},
		{Color: cBrandFill.Alpha(0.045), At: 0.45},
		{Color: cBrandFill.Alpha(0), At: 1},
	}}
	emblemGradient = ui.LinearGradient{Angle: 140, Oklab: true, Stops: []ui.GradientStop{
		{Color: cBrandFill, At: 0},
		{Color: cBrandFill.Mix(cInkPrimary, 0.26), At: 1},
	}}
	tileUpdateGradient = ui.LinearGradient{Angle: 140, Oklab: true, Stops: []ui.GradientStop{
		{Color: cBrandFill, At: 0},
		{Color: cBrandFill.Mix(cInkPrimary, 0.26), At: 1},
	}}
)

// pagePadding keeps the sidebar and page headers clear of the window
// controls when the window uses TitleBarHidden. The top inset follows
// c.TitleBar(), which is zero in full screen and in headless tests, so the
// content runs to the top edge with room for the traffic lights only while
// they are there.
func (a *app) pagePadding(top, right, bottom, left float32) s.Attr {
	if a.ctx == nil {
		return s.Padding(top, right, bottom, left)
	}
	bar := a.ctx.TitleBar()
	return s.Dynamic(func() s.Attr {
		t := bar.Get().Bottom + 8
		if t < top {
			t = top
		}
		return s.Padding(t, right, bottom, left)
	})
}

const sidebarWidth float32 = 304

// Layout and text style roles.
var (
	styleRoot = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(0), s.Background(cAirBase))

	styleSidebar = s.Of(
		s.Width(sidebarWidth), s.Height(s.Fill), s.MinHeight(0),
		s.Gap(12),
		s.BorderWidth(0, 1, 0, 0), s.BorderColor(cHairline),
	)
	styleAir = s.Of(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Width(s.Fill), s.Height(s.Fill), ui.GradientFill(airGradient))

	stylePageBody = s.Of(s.Grow(1), s.Height(s.Fill), s.MinHeight(0), s.MinWidth(0), s.Gap(12), s.Direction(s.Vertical))

	stylePageTitle = s.Of(s.FontSize(lucentType.ScreenTitle), s.FontWeight(lucentWeight.ScreenTitle), s.TextColor(cInkPrimary), s.NoWrap(true))
	styleSection   = s.Of(s.FontSize(lucentType.Section), s.FontWeight(lucentWeight.Section), s.TextColor(cInkPrimary), s.NoWrap(true))
	styleCardTitle = s.Of(s.FontSize(lucentType.CardTitle), s.FontWeight(lucentWeight.CardTitle), s.TextColor(cInkPrimary))
	styleBody      = s.Of(s.FontSize(lucentType.Body), s.TextColor(cInkPrimary))
	styleCaption   = s.Of(s.FontSize(lucentType.Caption), s.TextColor(cInkSecondary))
	styleMeta      = s.Of(s.FontSize(lucentType.DenseMetadata), s.TextColor(cInkTertiary))

	styleCard = s.Of(
		s.Width(s.Fill),
		s.Padding(lucentDensity.CardPadding),
		s.Gap(lucentDensity.ContentGap),
		s.Radius(lucentRadius.Card),
		s.Background(cSurface.Alpha(0.94)),
		s.BorderWidth(1), s.BorderColor(cHairline),
		s.Shadow(s.BoxShadow{Y: lucentElevation.ContentShadowY, Blur: lucentElevation.ContentShadowBlur, Color: cShadow.Alpha(0.08)}),
		s.Overflow(s.Clip),
	)
	styleCardQuiet = s.Of(
		s.Width(s.Fill),
		s.Padding(lucentDensity.CardPadding),
		s.Gap(lucentDensity.ContentGap),
		s.Radius(lucentRadius.Panel),
		s.Background(cSurface.Alpha(0.94)),
		s.BorderWidth(1), s.BorderColor(cHairline),
		s.Overflow(s.Clip),
	)
)

// Control styles: one primary action per task region; press light scales and
// shifts colour in pressMs; disabled controls keep native semantics and use
// the disabled fill/text roles rather than fading a live control.
var (
	btnBase = s.Of(
		s.Height(36), s.Padding(0, 14), s.Radius(999), s.Gap(6),
		s.FontSize(lucentType.Body), s.FontWeight(s.Medium),
		s.Cursor(s.CursorPointer),
		ui.Animate(transPress),
		s.Pressed(s.Scale(0.97)),
		s.Disabled(s.Background(cDisabledFill), s.TextColor(cDisabledText), s.BorderColor(cHairline), s.Opacity(1), s.Scale(1), s.Cursor(s.CursorNotAllowed)),
	)

	btnSecondary = s.Of(
		btnBase,
		s.Background(cSurfaceSoft), s.BorderWidth(1), s.BorderColor(cHairline), s.TextColor(cInkPrimary),
		s.Hover(s.Background(cHover), s.BorderColor(cStroke), s.Y(-1)),
		s.Pressed(s.Background(cPressed), s.Y(0), s.Scale(0.97)),
	)
	btnPrimaryStyle = s.Of(
		btnBase,
		s.Background(cBrandFill), s.BorderWidth(1), s.BorderColor(cBrandFill), s.TextColor(cBrandOnFill),
		s.Hover(s.Background(cBrandHover), s.BorderColor(cBrandHover), s.Y(-1)),
		s.Pressed(s.Background(cBrandPressed), s.BorderColor(cBrandPressed), s.Y(0), s.Scale(0.97)),
	)
	btnGhostStyle = s.Of(
		btnBase,
		s.Height(32), s.Padding(0, 10),
		s.Background(s.Transparent), s.BorderWidth(0), s.TextColor(cInkSecondary),
		s.Hover(s.Background(cHover), s.TextColor(cInkPrimary)),
		s.Pressed(s.Background(cPressed), s.Y(0), s.Scale(0.97)),
	)
	btnNavStyle = s.Of(
		btnBase,
		s.Grow(1), s.Height(34), s.Padding(0, 8), s.Radius(10), s.Gap(6),
		s.FontSize(12), s.TextColor(cInkSecondary),
		s.Background(s.Transparent), s.BorderWidth(1), s.BorderColor(s.Transparent),
		s.Hover(s.Background(cHover), s.TextColor(cInkPrimary)),
		s.Pressed(s.Background(cPressed), s.Y(0), s.Scale(0.98)),
	)
	btnChipStyle = s.Of(
		btnBase,
		s.Height(26), s.Padding(0, 10), s.Radius(999), s.Gap(4),
		s.FontSize(lucentType.Caption), s.TextColor(cInkSecondary),
		s.Background(s.Transparent), s.BorderWidth(1), s.BorderColor(s.Transparent),
		s.Hover(s.Background(cHover), s.TextColor(cInkPrimary), s.BorderColor(cHairline)),
		s.Pressed(s.Background(cPressed), s.Y(0), s.Scale(0.97)),
	)
)

// Badge styles. Status never relies on hue alone: every badge carries a glyph
// and a text label.
var (
	badgeBase = s.Of(
		s.Height(24), s.Padding(0, 9), s.Radius(999), s.Gap(4),
		s.BorderWidth(1),
		s.NoWrap(true),
	)
	chipBase = s.Of(
		s.Height(26), s.Padding(0, 9), s.Radius(lucentRadius.Small), s.Gap(5),
		s.BorderWidth(1), s.BorderColor(cHairline), s.Background(cSurfaceSoft),
	)
)

// tone is the semantic status shared by badges, tiles, rows and checks.
type tone int

const (
	toneNeutral tone = iota
	toneInfo
	toneBrand
	tonePositive
	toneWarning
	toneNegative
)

func (t tone) fill() s.Color {
	switch t {
	case toneInfo:
		return cInfoFill
	case toneBrand:
		return cBrandFill
	case tonePositive:
		return cPositiveFill
	case toneWarning:
		return cWarningFill
	case toneNegative:
		return cNegativeFill
	default:
		return cSurfaceSoft
	}
}

func (t tone) onFill() s.Color {
	switch t {
	case toneInfo:
		return cInfoOn
	case toneBrand:
		return cBrandOnFill
	case tonePositive:
		return cPositiveOn
	case toneWarning:
		return cWarningOn
	case toneNegative:
		return cNegativeOn
	default:
		return cInkSecondary
	}
}

func (t tone) text() s.Color {
	switch t {
	case toneInfo:
		return cInfo
	case toneBrand:
		return cBrandText
	case tonePositive:
		return cPositive
	case toneWarning:
		return cWarning
	case toneNegative:
		return cNegative
	default:
		return cInkSecondary
	}
}

func (t tone) border() s.Color {
	if t == toneNeutral {
		return cHairline
	}
	return s.Transparent
}

// Reduce Transparency keeps the layout but swaps translucent control
// materials for their opaque roles.
func (a *app) material(solid, translucent s.Color) func() s.Color {
	return func() s.Color {
		if a.ctx != nil && a.ctx.Preferences().ReduceTransparency {
			return solid
		}
		return translucent
	}
}

func seconds(ms int) time.Duration { return time.Duration(ms) * time.Millisecond }

// ambientPulse returns the breathing opacity of the bounded hero glow, from
// 0.55 to 1 and back over the ambient motion period. Under Reduce Motion the
// loop rests at its end value, so the glow stays at its base opacity.
func ambientPulse(loop *ui.Animated) func() float32 {
	return func() float32 {
		t := float64(loop.Get())
		return float32(0.55 + 0.45*(0.5-0.5*math.Cos(2*math.Pi*t)))
	}
}
