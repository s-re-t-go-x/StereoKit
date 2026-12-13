// Package ui implements the MyGo retained-mode native Windows UI (Fluent layout)
// with electric-blue primary CTAs, signal-green status badges, zero decorative emojis,
// and headless ui.NewTester verification.
package ui

import (
	"bytes"
	_ "embed"
	"image/png"
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

//go:embed icon.svg
var appIconSVGBytes []byte

var iconBrand = ui.MustParseSVG(appIconSVGBytes)

// AppIconPNG rasterizes the embedded StereoKit vector icon to a square PNG.
func AppIconPNG(size int) ([]byte, error) {
	img := iconBrand.Image(size, size, nil)
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// BuildLightTheme constructs the Win11 Fluent light theme (#0F62FE accent, #15803D status).
func BuildLightTheme() *ui.Theme {
	t := ui.LightTheme()
	t.Dark = false
	t.Background = s.Hex("#F3F5F8")
	t.Surface = s.Hex("#FFFFFF")
	t.SurfaceHover = s.Hex("#EFF3F8")
	t.SurfacePressed = s.Hex("#E4EAF2")
	t.Border = s.Hex("#DDE3EC")
	t.BorderStrong = s.Hex("#B8C4D4")
	t.Text = s.Hex("#14171D")
	t.TextMuted = s.Hex("#556070")
	t.Accent = s.Hex("#0F62FE")
	t.AccentHover = s.Hex("#0353E9")
	t.AccentPressed = s.Hex("#003DB8")
	t.AccentText = s.Hex("#FFFFFF")
	t.InactiveAccent = s.Hex("#0F62FE")
	t.Success = s.Hex("#15803D")
	t.Warning = s.Hex("#B45309")
	t.Danger = s.Hex("#DC2626")
	t.Radius = 6
	t.Spacing = 4
	t.FontSize = 13
	return t
}

// BuildDarkTheme constructs the Win11 Fluent dark theme (#4D8EFF accent, #34D399 status).
func BuildDarkTheme() *ui.Theme {
	t := ui.DarkTheme()
	t.Dark = true
	t.Background = s.Hex("#14181F")
	t.Surface = s.Hex("#1C222B")
	t.SurfaceHover = s.Hex("#242C38")
	t.SurfacePressed = s.Hex("#2C3646")
	t.Border = s.Hex("#2D3644")
	t.BorderStrong = s.Hex("#435066")
	t.Text = s.Hex("#F1F5F9")
	t.TextMuted = s.Hex("#94A3B8")
	t.Accent = s.Hex("#4D8EFF")
	t.AccentHover = s.Hex("#6EA4FF")
	t.AccentPressed = s.Hex("#3676E8")
	t.AccentText = s.Hex("#0B1220")
	t.InactiveAccent = s.Hex("#4D8EFF")
	t.Success = s.Hex("#34D399")
	t.Warning = s.Hex("#FBBF24")
	t.Danger = s.Hex("#F87171")
	t.Radius = 6
	t.Spacing = 4
	t.FontSize = 13
	return t
}

func svgIcon(shapes string) *ui.SVG {
	return ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">` + shapes + `</svg>`))
}

var (
	iconQuick   = svgIcon(`<polygon points="13 2 3 14 12 14 11 22 21 10 12 10 13 2"/>`)
	iconReview  = svgIcon(`<path d="M9 11l3 3L22 4"/><path d="M21 12v7a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h11"/>`)
	iconMixer   = svgIcon(`<line x1="4" y1="21" x2="4" y2="14"/><line x1="4" y1="10" x2="4" y2="3"/><line x1="12" y1="21" x2="12" y2="12"/><line x1="12" y1="8" x2="12" y2="3"/><line x1="20" y1="21" x2="20" y2="16"/><line x1="20" y1="12" x2="20" y2="3"/><line x1="2" y1="14" x2="6" y2="14"/><line x1="10" y1="8" x2="14" y2="8"/><line x1="18" y1="16" x2="22" y2="16"/>`)
	iconAudio   = svgIcon(`<polygon points="11 5 6 9 2 9 2 15 6 15 11 19 11 5"/><path d="M15.54 8.46a5 5 0 0 1 0 7.07"/><path d="M19.07 4.93a10 10 0 0 1 0 14.14"/>`)
	iconBrowser = svgIcon(`<circle cx="12" cy="12" r="9"/><line x1="3" y1="12" x2="21" y2="12"/><path d="M12 3a14 14 0 0 1 0 18M12 3a14 14 0 0 0 0 18"/>`)
	iconDriver  = svgIcon(`<rect x="4" y="4" width="16" height="16" rx="2"/><rect x="9" y="9" width="6" height="6"/><path d="M9 1v3M15 1v3M9 20v3M15 20v3M20 9h3M20 14h3M1 9h3M1 14h3"/>`)
)

// Preview-aligned 3-layer color hierarchy & semantic soft tints (Light + Dark).
var (
	colSidebarBg    = s.LightDark(s.Hex("#EAEFF5"), s.Hex("#10141A"))
	colSubtleBg     = s.LightDark(s.Hex("#EFF3F8"), s.Hex("#222936"))
	colAccentSoft   = s.LightDark(s.Hex("#EBF2FF"), s.RGBA(77, 142, 255, 0.16))
	colAccentBorder = s.LightDark(s.Hex("#B8D2FF"), s.RGBA(77, 142, 255, 0.40))
	colSignalSoft   = s.LightDark(s.Hex("#E9F8EE"), s.RGBA(52, 211, 153, 0.15))
	colSignalBorder = s.LightDark(s.Hex("#B6E5C6"), s.RGBA(52, 211, 153, 0.36))
	colWarnSoft     = s.LightDark(s.Hex("#FEF4E4"), s.RGBA(251, 191, 36, 0.14))
	colWarnBorder   = s.LightDark(s.Hex("#F7D49B"), s.RGBA(251, 191, 36, 0.38))
	colDangerSoft   = s.LightDark(s.Hex("#FDECEC"), s.RGBA(248, 113, 113, 0.15))
	colDangerBorder = s.LightDark(s.Hex("#F9BABA"), s.RGBA(248, 113, 113, 0.38))
	colNeutralSoft  = s.LightDark(s.Hex("#E8EDF4"), s.Hex("#27303F"))
	colTrackBg      = s.LightDark(s.Hex("#DDE3EC"), s.Hex("#2D3644"))
)

var (
	stRoot       = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background), s.TextColor(s.Palette.Text))
	stTopBar     = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(8), s.Background(colSidebarBg), s.BorderWidth(0, 0, 1, 0), s.BorderColor(s.Palette.Border), s.NoShrink(true))
	stBodyRow    = s.Of(s.Direction(s.Horizontal), s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Align(s.Stretch))
	stSideCol    = s.Of(s.Width(216), s.NoShrink(true), s.Background(colSidebarBg), s.BorderWidth(0, 1, 0, 0), s.BorderColor(s.Palette.Border), s.Height(s.Fill))
	stMainScroll = s.Of(s.Grow(1), s.MinWidth(0), s.MinHeight(0), s.Padding(20, 24), s.Gap(14))
	stStatusBar  = s.Of(s.Height(30), s.Padding(0, 14), s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(10), s.Background(colSidebarBg), s.BorderWidth(1, 0, 0, 0), s.BorderColor(s.Palette.Border), s.NoShrink(true))
	stLogDrawer  = s.Of(s.Height(156), s.Padding(10, 14), s.Gap(6), s.Background(s.Palette.Surface), s.BorderWidth(1, 0, 0, 0), s.BorderColor(s.Palette.Border), s.NoShrink(true))
	stCard       = s.Of(s.Padding(16, 18), s.Gap(10), s.Radius(10), s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Shadow(s.BoxShadow{Y: 1, Blur: 2, Color: s.RGBA(15, 23, 42, 0.04)}), s.Width(s.Fill))
	stSubtleRow  = s.Of(s.Padding(9, 12), s.Radius(7), s.Background(colSubtleBg), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Width(s.Fill))
	stCompactBtn = s.Of(s.Padding(4, 10), s.FontSize(12))
	stPageTitle  = s.Of(s.FontSize(20), s.FontWeight(s.Bold))
	stCardTitle  = s.Of(s.FontSize(14), s.FontWeight(s.Semibold))
	stMuted      = s.Of(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	stSmall      = s.Of(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
	stRowCenter  = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(8))
	stRowWrap    = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(8), s.Wrap(true))
	stRowBetween = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8), s.Width(s.Fill))
)

func card(title string, body func()) ui.Element {
	return ui.Column().BaseStyle(stCard).Children(func() {
		if title != "" {
			ui.Text(title).Style(stCardTitle)
		}
		body()
	})
}

func badgeColors(level string) (fg, bg, border s.Color) {
	switch level {
	case "ok":
		return s.Palette.Success, colSignalSoft, colSignalBorder
	case "warn":
		return s.Palette.Warning, colWarnSoft, colWarnBorder
	case "error":
		return s.Palette.Danger, colDangerSoft, colDangerBorder
	case "accent":
		return s.Palette.Accent, colAccentSoft, colAccentBorder
	default:
		return s.Palette.TextMuted, colNeutralSoft, s.Palette.Border
	}
}

func statusBadge(label, level string) ui.Element {
	fg, bg, border := badgeColors(level)
	return ui.Box().Style(
		s.Padding(2, 8),
		s.Radius(999),
		s.Background(bg),
		s.BorderWidth(1),
		s.BorderColor(border),
		s.NoShrink(true),
	).Children(func() {
		ui.Text(label).Style(s.FontSize(11), s.FontWeight(s.Semibold), s.TextColor(fg), s.SingleLine(true))
	})
}

func bannerBox(text, level string) ui.Element {
	fg, bg, border := badgeColors(level)
	if level == "" || level == "neutral" {
		fg = s.Palette.Text
		bg = colSubtleBg
		border = s.Palette.Border
	}
	return ui.Box().Style(
		s.Padding(10, 12),
		s.Radius(8),
		s.BorderWidth(1),
		s.BorderColor(border),
		s.Background(bg),
		s.Width(s.Fill),
	).Children(func() {
		ui.Text(text).Style(s.FontSize(12), s.TextColor(fg))
	})
}

func stepNumCircle(num int, done, current bool) ui.Element {
	bg := colNeutralSoft
	fg := s.Palette.TextMuted
	text := strconv.Itoa(num)
	if done {
		bg = s.Palette.Success
		fg = s.Hex("#FFFFFF")
		text = "✓"
	} else if current {
		bg = s.Palette.Accent
		fg = s.Hex("#FFFFFF")
	}
	return ui.Box().Style(
		s.Width(24),
		s.Height(24),
		s.Radius(12),
		s.Background(bg),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.NoShrink(true),
	).Children(func() {
		ui.Text(text).Style(s.FontSize(12), s.FontWeight(s.Bold), s.TextColor(fg), s.SingleLine(true))
	})
}

func progressBar(pct float32, complete bool) ui.Element {
	fill := s.Palette.Accent
	if complete {
		fill = s.Palette.Success
	}
	clamped := max(float32(0), min(float32(100), pct))
	return ui.Box().Style(
		s.Width(190),
		s.Height(6),
		s.Radius(3),
		s.Background(colTrackBg),
		s.Overflow(s.Clip),
		s.NoShrink(true),
	).Children(func() {
		if clamped > 0 {
			ui.Box().Style(s.Height(s.Fill), s.Width(s.Percent(clamped)), s.Background(fill), s.Radius(3))
		}
	})
}

func chipToggle(label string, active bool, onClick func()) ui.Element {
	bg := colSubtleBg
	border := s.Palette.Border
	fg := s.Palette.Text
	if active {
		bg = colAccentSoft
		border = s.Palette.Accent
		fg = s.Palette.Accent
	}
	return ui.Box().Role(ui.RoleButton).Focusable().Label(label).Style(
		s.Direction(s.Horizontal),
		s.Align(s.Center),
		s.Padding(5, 11),
		s.Radius(999),
		s.Background(bg),
		s.BorderWidth(1),
		s.BorderColor(border),
		s.Cursor(s.CursorPointer),
		s.Hover(s.BorderColor(s.Palette.Accent)),
		s.NoShrink(true),
	).OnClick(onClick).Children(func() {
		ui.Text(label).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(fg), s.SingleLine(true))
	})
}

func panRail(pos string, muted bool) ui.Element {
	justify := s.Center
	thumbColor := s.Palette.Accent
	switch pos {
	case "left":
		justify = s.Start
	case "right":
		justify = s.End
	}
	if muted {
		thumbColor = s.Palette.TextMuted
	}
	return ui.Row().Style(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(4), s.Width(s.Fill)).Children(func() {
		ui.Text("L").Style(s.FontSize(10), s.FontWeight(s.Bold), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
		ui.Row().Style(
			s.Direction(s.Horizontal),
			s.Align(s.Center),
			s.Justify(justify),
			s.Grow(1),
			s.Height(6),
			s.Padding(0, 1),
			s.Radius(3),
			s.Background(colTrackBg),
		).Children(func() {
			ui.Box().Style(s.Width(10), s.Height(10), s.Radius(5), s.Background(thumbColor), s.BorderWidth(2), s.BorderColor(s.Palette.Surface), s.NoShrink(true))
		})
		ui.Text("R").Style(s.FontSize(10), s.FontWeight(s.Bold), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
	})
}
