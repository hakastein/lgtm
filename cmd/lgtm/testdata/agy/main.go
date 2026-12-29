// A stand-in for the Antigravity CLI: signed in, with one model at two efforts.
package main

import (
	"fmt"
	"os"
)

func main() {
	if len(os.Args) != 2 || os.Args[1] != "models" {
		fmt.Fprintln(os.Stderr, "unexpected arguments:", os.Args[1:])
		os.Exit(2)
	}
	fmt.Println("Fetching available models...")
	fmt.Println("gemini-4-neon-high\tGemini 4 Neon (High)")
	fmt.Println("gemini-4-neon-low\tGemini 4 Neon (Low)")
}
