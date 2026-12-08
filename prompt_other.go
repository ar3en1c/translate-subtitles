//go:build !windows

package main

import (
	"os"
	"os/exec"
	"strings"
)

func hideInputEcho(input *os.File) (func() error, error) {
	terminal := func(option string) *exec.Cmd {
		command := exec.Command("stty", option)
		command.Stdin = input
		return command
	}
	state, err := terminal("-g").Output()
	if err != nil {
		return nil, err
	}
	if err := terminal("-echo").Run(); err != nil {
		return nil, err
	}
	return func() error { return terminal(strings.TrimSpace(string(state))).Run() }, nil
}
