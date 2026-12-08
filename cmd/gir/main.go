// Command gir работает с набором git-репозиториев как с единой системой.
package main

import (
	"os"

	"github.com/week-book/gir/internal/cli"
)

// version подставляется при сборке через -ldflags.
var version = "dev"

func main() {
	os.Exit(cli.Run(version, os.Args[1:], os.Stdout, os.Stderr))
}
