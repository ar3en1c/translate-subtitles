package main

import (
	"os"
	"syscall"
)

func hideInputEcho(input *os.File) (func() error, error) {
	const enableEchoInput = 0x0004
	handle := input.Fd()
	var original uint32
	if err := syscall.GetConsoleMode(syscall.Handle(handle), &original); err != nil {
		return nil, err
	}
	setConsoleMode := syscall.NewLazyDLL("kernel32.dll").NewProc("SetConsoleMode")
	setMode := func(mode uint32) error {
		ok, _, err := setConsoleMode.Call(handle, uintptr(mode))
		if ok == 0 {
			return err
		}
		return nil
	}
	if err := setMode(original &^ enableEchoInput); err != nil {
		return nil, err
	}
	return func() error { return setMode(original) }, nil
}
