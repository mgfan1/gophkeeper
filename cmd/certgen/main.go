package main

import (
	"os"

	"github.com/mgfan1/gophkeeper/internal/certgen"
)

func main() {
	os.Exit(certgen.Run(os.Args[1:], os.Stdout, os.Stderr))
}
