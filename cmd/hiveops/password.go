package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"

	"golang.org/x/term"
)

func passwordLine(input io.Reader) (string, error) {
	scanner := bufio.NewScanner(input)
	scanner.Buffer(make([]byte, 128), 1024)
	if !scanner.Scan() {
		return "", errors.New("password input missing or too long")
	}
	return scanner.Text(), nil
}

func readNewPassword() (string, error) {
	fmt.Fprintln(os.Stderr, "Enter new password (12-72 bytes).")
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		return passwordLine(os.Stdin)
	}
	first, err := term.ReadPassword(fd)
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", errors.New("cannot read terminal password")
	}
	fmt.Fprintln(os.Stderr, "Confirm new password:")
	second, err := term.ReadPassword(fd)
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", errors.New("cannot read terminal confirmation")
	}
	if string(first) != string(second) {
		return "", errors.New("passwords do not match")
	}
	return string(first), nil
}
