// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"github.com/egoist/mygo/ui"

	"github.com/gexiaosen/farrier/internal/appicon"
)

// appIconSide is the decoded icon size kept in memory: enough for the 54 DIP
// hero at 2x, and plenty for the 34 DIP list tile.
const appIconSide = 128

// appIcon returns the installed app's own icon, read from its bundle and
// cached by path. nil means the bundle has no readable icon and the caller
// should show its monogram fallback.
func (a *app) appIcon(r row) *ui.Bitmap {
	key := r.IconPath
	if key == "" {
		key = r.Path
	}
	if key == "" {
		return nil
	}
	if a.iconCache == nil {
		a.iconCache = map[string]*ui.Bitmap{}
	}
	if ic, ok := a.iconCache[key]; ok {
		return ic
	}
	var ic *ui.Bitmap
	if data, err := appicon.PNG(key); err == nil {
		if bmp, err := ui.DecodeBitmapScaled(data, appIconSide); err == nil {
			ic = bmp
		}
	}
	a.iconCache[key] = ic
	return ic
}
