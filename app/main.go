// SPDX-License-Identifier: GPL-3.0-or-later

// Command app is Farrier's desktop UI, built with MyGo (github.com/egoist/mygo).
//
// This is the M0 spike: a tray icon, a main window and a 200-row virtualized
// list, enough to prove the toolchain, the native widgets and the build
// before the real UI lands in M6.
package main

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"log"
	"math"
	"runtime"
	"slices"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// row is one fake app in the spike list.
type row struct {
	ID      int
	Name    string
	Version string
}

const rowCount = 200

// app is the state the window shows, in signals: the elements that show
// them change as they do.
type app struct {
	rows *ui.Signal[[]row]
	win  *mygo.Window
	tray *mygo.Tray
}

func newApp() *app {
	rows := make([]row, rowCount)
	for i := range rows {
		rows[i] = row{
			ID:      i,
			Name:    fmt.Sprintf("Example App %03d", i+1),
			Version: fmt.Sprintf("%d.%d.%d", i%5+1, i/3%10, i%10),
		}
	}
	return &app{rows: ui.NewSignalFunc(rows, slices.Equal)}
}

var (
	page     = s.Of(s.Width(s.Fill), s.Height(s.Fill))
	header   = s.Of(s.Width(s.Fill), s.Padding(16), s.Gap(12), s.Align(s.Center))
	title    = s.Of(s.FontSize(20), s.FontWeight(s.Bold), s.Grow(1))
	muted    = s.TextColor(s.Palette.TextMuted)
	listPane = s.Of(s.Grow(1), s.Padding(12, 0))
	rowStyle = s.Of(s.Gap(12), s.Align(s.Center), s.Padding(8, 4))
)

// view makes the window's interface. It runs once, as the window opens.
func (a *app) view() {
	ui.Column().Style(page).Children(func() {
		ui.Row().Style(header).Children(func() {
			ui.Text("Farrier").Style(title)
			ui.Textf("%d apps", rowCount).Style(muted)
			ui.PrimaryButton("Check for Updates").OnClick(func() {})
		})
		ui.List(a.rows, func(r row) int { return r.ID }, func(r row, _ ui.ListRow) {
			ui.Row().Style(rowStyle).Children(func() {
				ui.Text(r.Name).Style(s.Grow(1))
				ui.Text(r.Version).Style(muted)
			})
		}).RowHeight(34).Overscan(4).Style(listPane)
	})
}

// ready runs once the app is up: it installs the menu bar icon and opens
// the main window.
func (a *app) ready() {
	a.setupTray()
	a.win = mygo.NewWindow(mygo.WindowOptions{
		Title:     "Farrier",
		Width:     560,
		Height:    480,
		MinWidth:  360,
		MinHeight: 280,
		// Opens where the user left it last time.
		StateKey: "main",
		// The window shows the interface MyGo draws, not a web page.
		Content: ui.View(a.view),
	})
}

func (a *app) setupTray() {
	tray, err := mygo.NewTray(mygo.TrayOptions{
		ID:             "farrier",
		Icon:           trayIcon(),
		IconIsTemplate: true,
		ToolTip:        "Farrier",
	})
	if err != nil {
		log.Printf("farrier: tray unavailable: %v", err)
		return
	}
	a.tray = tray
	tray.SetMenu(mygo.NewMenu([]*mygo.MenuItem{
		{Label: "Open Farrier", Click: func(*mygo.MenuItem, *mygo.Window) { a.showWindow() }},
		mygo.Separator(),
		{Role: mygo.RoleQuit},
	}))
	if runtime.GOOS != "linux" {
		// On Linux (AppIndicator) the menu is all a tray icon has.
		tray.OnClick(a.showWindow)
		tray.OnRightClick(func() { tray.PopUpMenu() })
	}
}

func (a *app) showWindow() {
	if a.win == nil {
		return
	}
	a.win.Show()
	a.win.Focus()
}

// trayIcon draws a 32x32 template icon: a plain ring, opaque where the icon
// is. macOS tints template icons itself.
func trayIcon() []byte {
	const size = 32
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	c := float64(size) / 2
	for y := range size {
		for x := range size {
			d := math.Hypot(float64(x)+0.5-c, float64(y)+0.5-c)
			if d >= 9 && d <= 12.5 {
				img.SetNRGBA(x, y, color.NRGBA{A: 255})
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

func main() {
	a := newApp()
	mygo.App.SetName("Farrier")
	mygo.App.WhenReady(a.ready)
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
