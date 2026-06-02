//go:build !darwin && !linux

package main

import (
	"fmt"
	"os"
)

func readPassword(prompt string) (string, error) {
	fmt.Fprint(os.Stderr, prompt)
	return readPasswordLine()
}
