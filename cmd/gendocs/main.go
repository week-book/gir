// Command gendocs печатает справочник команд gir (Markdown) в stdout: make docs.
package main

import (
	"fmt"
	"os"

	"github.com/week-book/gir/internal/cli"
)

func main() {
	if err := cli.WriteReference(os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "gendocs:", err)
		os.Exit(1)
	}
}
