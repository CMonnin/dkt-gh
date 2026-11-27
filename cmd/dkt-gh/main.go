// Command dkt-gh is a dkt inbox plugin for GitHub notifications.
package main

import (
	"os"

	"github.com/CMonnin/dkt-gh/internal/gh"
)

func main() {
	os.Exit(gh.Run(os.Args[1:], gh.Options{Stdout: os.Stdout, Stderr: os.Stderr, API: "https://api.github.com"}))
}
