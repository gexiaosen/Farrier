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
	"log"
	"os"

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

// setupWindow opens the main window. It runs once the app is up. Farrier
// lives only in the Dock: there is no menu bar item, and closing the last
// window quits the app (MyGo's default when no OnWindowAllClosed listener
// keeps it running).
func (a *app) setupWindow() {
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
	a.scheduleSelfCheck()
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
