// SPDX-License-Identifier: GPL-3.0-or-later

// Command app is Farrier's desktop UI, built with MyGo (github.com/egoist/mygo).
//
// It is a thin native window over internal/engine: the same core the CLI
// drives, called in-process. The window lists the apps with updates, shows
// versions, size, source and release notes, upgrades one or all of them and
// skips a version; a permission page walks through App Management when macOS
// has not granted it yet.
package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"log"
	"math"
	"os"
	"runtime"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/gexiaosen/farrier/internal/cli"
	"github.com/gexiaosen/farrier/internal/engine"
)

// trafficLightInset places the window controls at Lucent UI's regular
// screenMargin (16 DIP) from the top and left edges, so they sit on the
// same window padding grid as the sidebar content instead of hugging the
// corner. MyGo positions the close button's top-left corner here.
const trafficLightInset = 16

// setupWindow installs the menu bar icon and opens the main window. It
// runs once the app is up.
func (a *app) setupWindow() {
	a.setupTray()
	a.syncLaunchAtLogin()
	win := mygo.NewWindow(mygo.WindowOptions{
		Title:     "Farrier",
		Width:     1060,
		Height:    700,
		MinWidth:  860,
		MinHeight: 600,
		// The page paints the whole window under the traffic lights; the
		// sidebar and page headers leave room for them via c.TitleBar().
		TitleBarStyle:        mygo.TitleBarHidden,
		TrafficLightPosition: &mygo.Point{X: trafficLightInset, Y: trafficLightInset},
		// Opens where the user left it last time.
		StateKey: "main",
		Content:  ui.View(a.view),
	})
	a.mygoWin = win
	a.win = win
	a.scheduleAutoCheck()
}

func (a *app) showWindow() {
	if a.win == nil {
		return
	}
	a.win.Show()
	a.win.Focus()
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
	tray.SetMenu(mygo.NewMenu([]*mygo.MenuItem{
		{Label: "Open Farrier", Click: func(*mygo.MenuItem, *mygo.Window) { a.showWindow() }},
		{Label: "Check for Updates", Click: func(*mygo.MenuItem, *mygo.Window) { a.post(a.startCheck) }},
		mygo.Separator(),
		{Role: mygo.RoleQuit},
	}))
	if runtime.GOOS != "linux" {
		// On Linux (AppIndicator) the menu is all a tray icon has.
		tray.OnClick(a.showWindow)
		tray.OnRightClick(func() { tray.PopUpMenu() })
	}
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
	// CLI subcommands run before MyGo starts so `farrier doctor`, `list`
	// and the rest work over SSH or on a headless Linux machine. A bare
	// desktop launch (or Finder's -psn_* argument) still opens the window.
	if args := os.Args[1:]; cli.IsInvocation(args) {
		cli.SetVersion(mygo.App.Version())
		os.Exit(cli.Main(args))
	}
	var b backend
	eng, err := engine.Open()
	if err == nil {
		defer eng.Close()
		b = eng
	}
	a := newApp(b)
	a.version = mygo.App.Version()
	a.sys = mygoSystem{parent: func() *mygo.Window { return a.mygoWin }}
	if a.sys != nil {
		a.sys.SetAppearance(a.appearanceMode)
	}
	if err != nil {
		a.notice.Set("无法打开 Farrier 数据：" + err.Error())
	}
	mygo.App.SetName("Farrier")
	mygo.App.WhenReady(a.setupWindow)
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
