package main

import (
	"os"

	"github.com/bppdddqqqq/antler/internal/cli"
)

func main() {
	os.Exit(cli.Execute(os.Args[1:], os.Stdout, os.Stderr))
}
