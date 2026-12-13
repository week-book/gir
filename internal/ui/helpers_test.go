package ui

import "os"

func openNull() (*os.File, error) { return os.Open(os.DevNull) }
