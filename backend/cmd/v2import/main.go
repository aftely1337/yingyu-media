package main

import (
	"os"

	"github.com/nianzhibai/91/backend/internal/v2"
)

func main() {
	os.Exit(v2.RunCLI(os.Args[1:], os.Stdout, os.Stderr))
}
