package main

import (
	"errors"
	"fmt"
	"log"
	"os"
)

// gui is set by build.sh in the build without a console.
var gui string

var devCommands = []struct {
	name, help string
	run        func(args []string) error
}{
	{"app", "the real app, with its messages in the terminal", devApp},
	{"ui", "the page with a pretend backend", devUI},
	{"setup", "installs the game server (about 2.4 GB) with everything on it", devSetup},
	{"start", "starts the server on a map, for example: dev start surf_kitsune", devStart},
}

func main() {
	log.SetFlags(0)
	if gui != "" {
		err := errors.New("surf.exe is only the app. Use surf-dev.exe for commands")
		if len(os.Args) == 1 {
			err = startApp("")
		} else if len(os.Args) == 2 && os.Args[1] == "uninstall" { // from Windows' list of installed apps
			err = startApp("#uninstall")
		}
		if err != nil {
			showError("MySurf could not start.\n\n" + err.Error())
			os.Exit(1)
		}
		return
	}
	if len(os.Args) >= 3 && os.Args[1] == "dev" {
		for _, c := range devCommands {
			if c.name == os.Args[2] {
				if err := c.run(os.Args[3:]); err != nil {
					log.Fatal(err)
				}
				return
			}
		}
	}
	fmt.Println("Which command?")
	for _, c := range devCommands {
		fmt.Printf("  dev %-13s %s\n", c.name, c.help)
	}
	os.Exit(2)
}
