// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"os"

	"github.com/egoist/mygo"

	"github.com/gexiaosen/farrier/internal/settings"
)

// system is the desktop integration the settings page needs. Tests inject
// a fake so no window or OS state is touched.
type system interface {
	OpenAtLogin() bool
	SetOpenAtLogin(bool) error
	// ChooseFolder opens a folder picker; ("", nil) means cancelled.
	ChooseFolder(title, start string) (string, error)
	// OpenPath opens a directory in the file manager.
	OpenPath(path string) error
	// SetAppearance applies the window appearance to native window chrome.
	SetAppearance(settings.Appearance)
}

// mygoSystem is the real implementation backed by MyGo.
type mygoSystem struct {
	parent func() *mygo.Window
}

func (mygoSystem) OpenAtLogin() bool { return mygo.App.OpenAtLogin() }

func (mygoSystem) SetOpenAtLogin(on bool) error { return mygo.App.SetOpenAtLogin(on) }

func (m mygoSystem) ChooseFolder(title, start string) (string, error) {
	var parent *mygo.Window
	if m.parent != nil {
		parent = m.parent()
	}
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Parent:            parent,
		Title:             title,
		DefaultPath:       start,
		ButtonLabel:       "选择",
		Directory:         true,
		CreateDirectories: true,
	})
	if err != nil || len(paths) == 0 {
		return "", err
	}
	return paths[0], nil
}

func (mygoSystem) SetAppearance(mode settings.Appearance) {
	switch mode {
	case settings.AppearanceLight:
		mygo.Theme.SetSource(mygo.ThemeLight)
	case settings.AppearanceDark:
		mygo.Theme.SetSource(mygo.ThemeDark)
	default:
		mygo.Theme.SetSource(mygo.ThemeSystem)
	}
}

func (mygoSystem) OpenPath(path string) error {
	if err := os.MkdirAll(path, 0o755); err != nil {
		return err
	}
	return mygo.Shell.OpenPath(path)
}
