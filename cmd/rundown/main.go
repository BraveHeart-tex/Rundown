// Command rundown profiles finished coding agent sessions.
package main

import (
	"os"

	"github.com/BraveHeart-tex/Rundown/internal/cli"
)

func main() {
	os.Exit(cli.Run(os.Args[1:], os.Stdout, os.Stderr, os.Getenv))
}
