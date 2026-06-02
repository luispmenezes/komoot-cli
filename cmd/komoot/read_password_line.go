package main

import (
	"fmt"
	"os"
)

func readPasswordLine() (string, error) {
	var line string
	_, err := fmt.Fscanln(os.Stdin, &line)
	return line, err
}
