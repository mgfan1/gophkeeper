package main

import (
	"context"
	"os"

	"github.com/mgfan1/gophkeeper/internal/server"
)

func main() {
	if err := server.Run(context.Background(), os.Args[1:], os.Getenv, os.Stderr); err != nil {
		os.Exit(1)
	}
}
