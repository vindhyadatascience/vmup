//go:build !desktop && !server

package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Fprintln(os.Stderr, `vmup-app was built without its user interface: build it with "wails3 task build"`)
	os.Exit(1)
}
