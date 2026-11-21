// Command lorekeep runs the lorekeep server and its maintenance subcommands.
package main

import (
	"fmt"
	"os"
	"runtime/debug"
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == "version" {
		// Always present: the binary is built in module mode.
		info, _ := debug.ReadBuildInfo()
		fmt.Println("lorekeep", info.Main.Version, info.GoVersion)
		return
	}
	fmt.Fprintln(os.Stderr, "usage: lorekeep version")
	os.Exit(2)
}
