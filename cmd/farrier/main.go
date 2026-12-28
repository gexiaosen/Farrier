// SPDX-License-Identifier: GPL-3.0-or-later

// Command farrier is the command-line face of Farrier: it scans the apps
// installed on this machine, checks them for updates, verifies what it
// downloads and installs it.
package main

import (
	"os"

	"github.com/gexiaosen/farrier/internal/cli"
)

func main() {
	os.Exit(cli.Main(os.Args[1:]))
}
