package main

import (
	"os"

	"memodock/desktop/backend"
)

func main() {
	os.Exit(backend.AgentCLI(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
