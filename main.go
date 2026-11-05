package main

import (
	"fmt"
	"os"

	"github.com/github/gh-pr-artifact/internal/cmd"
)

var version = "dev"

func main() {
	root := cmd.NewRootCmd(cmd.MainDependencies(), version)
	if err := root.Execute(); err != nil {
		if err != cmd.ErrSilent {
			fmt.Fprintln(os.Stderr, err)
		}
		os.Exit(1)
	}
}
