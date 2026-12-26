// SPDX-License-Identifier: GPL-3.0-or-later

// Command farrier-helper performs the on-disk swap of an app once the target
// app has quit: back up the old bundle, move the staged bundle into place,
// relaunch, and roll back if anything fails. It is launched by farrier with
// a job file and is not meant to be run by hand.
//
// The real implementation lands in M4.
package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Fprintln(os.Stderr, "farrier-helper: not implemented yet (M4)")
	os.Exit(2)
}
