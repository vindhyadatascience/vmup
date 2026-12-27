//go:build !desktop

package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Fprintln(os.Stderr, `vmup-fluid was built without its user interface: build it with the tag "desktop"`)
	os.Exit(1)
}
