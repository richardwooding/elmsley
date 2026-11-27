// Command cmd builds the web client: go run ./build/cmd [out-dir].
package main

import (
	"fmt"
	"os"

	"github.com/richardwooding/elmsley/web/build"
)

func main() {
	out := "dist"
	if len(os.Args) > 1 {
		out = os.Args[1]
	}
	if err := build.Build("src", out); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
