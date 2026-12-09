package cli

import "github.com/week-book/gir/internal/git"

func gitClientWith(bin string) *git.Client { return &git.Client{Bin: bin} }
