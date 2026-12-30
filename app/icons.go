// SPDX-License-Identifier: GPL-3.0-or-later

package main

import "github.com/egoist/mygo/ui"

// Farrier's own line icons, drawn for this app on a 24×24 grid. They take the
// colour of the text around them; nothing here is borrowed from a third party.
func svgIcon(paths string) *ui.SVG {
	return ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">` + paths + `</svg>`))
}

var (
	// icoMark is the app icon's U horseshoe (horseshoe + Update) on its original
	// 24 grid: solid ink shape with four punched nail holes that read white
	// against the light emblem tile.
	icoMark     = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><path fill="currentColor" d="M6 4h3.2v6.5a2.8 2.8 0 0 0 5.6 0V4H18v6.8a6 6 0 0 1-12 0V4z"/><g fill="#FFFFFF"><circle cx="7.6" cy="5.93" r="0.42"/><circle cx="7.6" cy="8.6" r="0.42"/><circle cx="16.4" cy="5.93" r="0.42"/><circle cx="16.4" cy="8.6" r="0.42"/></g></svg>`))
	icoRefresh  = svgIcon(`<path d="M20 12a8 8 0 1 1-2.34-5.66"/><path d="M20 4v4h-4"/>`)
	icoShield   = svgIcon(`<path d="M12 3l7 3v5c0 4.5-3 8-7 10-4-2-7-5.5-7-10V6l7-3z"/><path d="M9 12l2.2 2.2L15.5 10"/>`)
	icoClock    = svgIcon(`<circle cx="12" cy="12" r="8.5"/><path d="M12 7.5V12l3 2"/>`)
	icoExternal = svgIcon(`<path d="M7 17L17 7"/><path d="M9 7h8v8"/>`)
	icoCopy     = svgIcon(`<rect x="9" y="9" width="10" height="10" rx="2"/><path d="M5 15V6a2 2 0 0 1 2-2h8"/>`)
	icoAlert    = svgIcon(`<path d="M12 4l9 15H3L12 4z"/><path d="M12 10v4"/><circle cx="12" cy="16.4" r="0.7" fill="currentColor"/>`)
	icoCheck    = svgIcon(`<path d="M5 12.5l4.5 4.5L19 7.5"/>`)
	icoClose    = svgIcon(`<path d="M6 6l12 12M18 6L6 18"/>`)
	icoHistory  = svgIcon(`<path d="M4 12a8 8 0 1 0 2.5-5.8"/><path d="M4 5v4h4"/><path d="M12 8v4l3 2"/>`)
	icoBolt     = svgIcon(`<path d="M13 3L5 13.5h5.5L10 21l8-10.5h-5.5L13 3z"/>`)
	// Sort direction glyphs: rising bars with an up arrow for ascending,
	// falling bars with a down arrow for descending.
	icoSortAsc  = svgIcon(`<path d="M4 7h4M4 12h7M4 17h10"/><path d="M18 19V5"/><path d="M14.5 8.5L18 5l3.5 3.5"/>`)
	icoSortDesc = svgIcon(`<path d="M4 7h10M4 12h7M4 17h4"/><path d="M18 5v14"/><path d="M14.5 15.5L18 19l3.5-3.5"/>`)
	// icoChevronDown marks a dropdown control.
	icoChevronDown = svgIcon(`<path d="M6 9l6 6 6-6"/>`)
	icoInbox       = svgIcon(`<path d="M4 13l2.5-7h11L20 13v5a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2v-5z"/><path d="M4 13h4.5l1.2 2h4.6l1.2-2H20"/>`)
	icoTray        = svgIcon(`<path d="M12 4v10"/><path d="M8 10.5l4 4 4-4"/><path d="M5 19h14"/>`)
	icoArrow       = svgIcon(`<path d="M5 12h14"/><path d="M13 6l6 6-6 6"/>`)
	icoSource      = svgIcon(`<circle cx="12" cy="12" r="8.5"/><path d="M3.5 12h17"/><path d="M12 3.5c2.5 2.3 3.8 5.2 3.8 8.5s-1.3 6.2-3.8 8.5c-2.5-2.3-3.8-5.2-3.8-8.5S9.5 5.8 12 3.5z"/>`)
	icoArchive     = svgIcon(`<path d="M4 8h16v11H4z"/><path d="M3 4h18v4H3z"/><path d="M10 12h4"/>`)
	icoDoc         = svgIcon(`<path d="M6 3h8l4 4v14H6z"/><path d="M14 3v4h4"/><path d="M9 12h6M9 16h6"/>`)
	icoGear        = svgIcon(`<circle cx="12" cy="12" r="3"/><path d="M19.4 15a1.7 1.7 0 0 0 .34 1.87l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.7 1.7 0 0 0-1.87-.34 1.7 1.7 0 0 0-1.03 1.56V21a2 2 0 1 1-4 0v-.09a1.7 1.7 0 0 0-1.11-1.56 1.7 1.7 0 0 0-1.87.34l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06a1.7 1.7 0 0 0 .34-1.87 1.7 1.7 0 0 0-1.56-1.03H3a2 2 0 1 1 0-4h.09A1.7 1.7 0 0 0 4.65 8.8a1.7 1.7 0 0 0-.34-1.87l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06a1.7 1.7 0 0 0 1.87.34h.08a1.7 1.7 0 0 0 1.03-1.56V3a2 2 0 1 1 4 0v.09a1.7 1.7 0 0 0 1.03 1.56 1.7 1.7 0 0 0 1.87-.34l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.7 1.7 0 0 0-.34 1.87v.08a1.7 1.7 0 0 0 1.56 1.03H21a2 2 0 1 1 0 4h-.09a1.7 1.7 0 0 0-1.51 1.03z"/>`)
	icoFolder      = svgIcon(`<path d="M3.5 7.5a2 2 0 0 1 2-2h3.6l2 2.2h7.4a2 2 0 0 1 2 2v7.3a2 2 0 0 1-2 2h-13a2 2 0 0 1-2-2V7.5z"/>`)
	icoPause       = svgIcon(`<path d="M9 5v14M15 5v14"/>`)
	icoPlay        = svgIcon(`<path d="M8 5l11 7-11 7V5z"/>`)
	icoStop        = svgIcon(`<rect x="6" y="6" width="12" height="12" rx="2"/>`)
)
