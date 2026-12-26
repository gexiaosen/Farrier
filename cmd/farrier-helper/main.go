// SPDX-License-Identifier: GPL-3.0-or-later

// Command farrier-helper performs the on-disk swap of an app once the target
// app has quit: back up the old bundle, move the staged bundle into place,
// relaunch, and roll back if anything fails. It is launched by farrier with
// a job file and is not meant to be run by hand.
package main

import (
	"flag"
	"fmt"
	"log"
	"os"

	"github.com/gexiaosen/farrier/internal/install"
	"github.com/gexiaosen/farrier/internal/model"
)

func main() {
	log.SetFlags(log.LstdFlags | log.Lmicroseconds)
	jobPath := flag.String("job", "", "path to the job file")
	flag.Parse()
	if *jobPath == "" {
		fmt.Fprintln(os.Stderr, "usage: farrier-helper --job <job.json>")
		os.Exit(2)
	}
	log.Printf("helper: job %s", *jobPath)
	res, err := install.RunJobFile(*jobPath)
	if err != nil {
		log.Printf("helper: %v", err)
		os.Exit(1)
	}
	if res.Warning != "" {
		log.Printf("helper: warning: %s", res.Warning)
	}
	if res.Error != "" {
		log.Printf("helper: %s: %s", res.Status, res.Error)
	} else {
		log.Printf("helper: %s", res.Status)
	}
	if res.Status != model.JobOK {
		os.Exit(1)
	}
}
