package ui

import (
	"image/color"
	"math"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"
)

// The panel hangs in a kitchen and is read from a step or two away, so
// everything is bigger than Fyne's desktop defaults: text a third larger, rows
// a finger high. The colours are dark, which is easier on the eyes at night
// and on the Pi's heat budget, with one warm accent for "this is playing".
var (
	colBackground = color.NRGBA{0x11, 0x13, 0x15, 0xff}
	colSurface    = color.NRGBA{0x1b, 0x1e, 0x22, 0xff}
	colRaised     = color.NRGBA{0x26, 0x2a, 0x30, 0xff}
	// colWave is the waveform yet to be played: lighter than colRaised, whose
	// thin columns on the background can hardly be seen from a step away.
	colWave       = color.NRGBA{0x5a, 0x60, 0x69, 0xff}
	colText       = color.NRGBA{0xec, 0xec, 0xec, 0xff}
	colDim        = color.NRGBA{0x80, 0x86, 0x8f, 0xff}
	colAccent     = color.NRGBA{0xf5, 0xa6, 0x23, 0xff}
	colAccentDim  = color.NRGBA{0x5c, 0x43, 0x16, 0xff}
	colOnAccent   = color.NRGBA{0x14, 0x10, 0x08, 0xff}
	colDanger     = color.NRGBA{0xe0, 0x4f, 0x4f, 0xff}
	colSeparator  = color.NRGBA{0x2a, 0x2e, 0x33, 0xff}
	colDropHint   = color.NRGBA{0xf5, 0xa6, 0x23, 0x30}
	colDropActive = color.NRGBA{0xf5, 0xa6, 0x23, 0x90}
	// colVirtualDim tints the tab row while a virtual player is steered:
	// another colour than for another player, for "several speakers".
	colVirtualDim = color.NRGBA{0x17, 0x4a, 0x55, 0xff}
)

// Sizes of our own, looked up through the theme like Fyne's.
const (
	sizeTitle  fyne.ThemeSizeName = "jp.title"
	sizeArtist fyne.ThemeSizeName = "jp.artist"
	sizeTime   fyne.ThemeSizeName = "jp.time"
)

// The two text sizes, before zoom: what the theme hands to Fyne's widgets.
const (
	unitsMain  = 20
	unitsSmall = 15
)

// Text sizes used by the hand-drawn widgets, which do not ask the theme.
const (
	textMain  = unitsMain * zoom
	textSmall = unitsSmall * zoom
)

// rowHeight is the height of a row in every list: two lines of text and
// enough room around them for a finger.
const rowHeight = 60 * zoom

type kitchenTheme struct{}

func (kitchenTheme) Color(n fyne.ThemeColorName, _ fyne.ThemeVariant) color.Color {
	switch n {
	case theme.ColorNameBackground:
		return colBackground
	case theme.ColorNameForeground:
		return colText
	case theme.ColorNamePrimary, theme.ColorNameFocus:
		return colAccent
	case theme.ColorNameForegroundOnPrimary:
		return colOnAccent
	case theme.ColorNameButton, theme.ColorNameInputBackground, theme.ColorNameMenuBackground, theme.ColorNameOverlayBackground:
		return colSurface
	case theme.ColorNameInputBorder, theme.ColorNameSeparator:
		return colSeparator
	case theme.ColorNamePlaceHolder, theme.ColorNameDisabled:
		return colDim
	case theme.ColorNameSelection:
		return colAccentDim
	case theme.ColorNameHover, theme.ColorNamePressed:
		return colRaised
	case theme.ColorNameError:
		return colDanger
	case theme.ColorNameScrollBar:
		return color.NRGBA{0xff, 0xff, 0xff, 0x40}
	}
	return theme.DefaultTheme().Color(n, theme.VariantDark)
}

func (kitchenTheme) Font(s fyne.TextStyle) fyne.Resource { return theme.DefaultTheme().Font(s) }

func (kitchenTheme) Icon(n fyne.ThemeIconName) fyne.Resource { return theme.DefaultTheme().Icon(n) }

func (kitchenTheme) Size(n fyne.ThemeSizeName) float32 { return scaled(n, zoom) }

// scaled is a size of the theme at a zoom. The padding is a whole number,
// because it is part of the distance between the rows of a list (listPitch).
func scaled(n fyne.ThemeSizeName, z float32) float32 {
	s := z * kitchenSize(n)
	if n == theme.SizeNamePadding {
		s = float32(math.Round(float64(s)))
	}
	return s
}

// kitchenSize is a size before zoom. Never return textMain or another size
// that has zoom in it already: on a phone the text of every label and every
// field came out at 0.36 of its size instead of 0.6.
func kitchenSize(n fyne.ThemeSizeName) float32 {
	switch n {
	case theme.SizeNameText:
		return unitsMain
	case theme.SizeNameCaptionText:
		return unitsSmall
	case theme.SizeNameSubHeadingText:
		return 24
	case theme.SizeNameHeadingText:
		return 28
	case theme.SizeNamePadding:
		return 6
	case theme.SizeNameInnerPadding:
		return 12
	case theme.SizeNameInlineIcon:
		return 28
	case theme.SizeNameScrollBar:
		return 10
	case theme.SizeNameScrollBarSmall:
		return 5
	case theme.SizeNameInputRadius, theme.SizeNameSelectionRadius:
		return 6
	case sizeTitle:
		return 36
	case sizeArtist:
		return 26
	case sizeTime:
		return 30
	}
	return theme.DefaultTheme().Size(n)
}
