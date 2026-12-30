//go:build !windows

package main

import (
	"errors"
	"log"
)

func openLink(address string) error { log.Print("would open ", address); return nil }
func showError(text string)         { log.Print(text) }
func addShortcut() error            { return nil }
func removeSelf(string)             {}

func pickFolder(string, string) (string, error) { return "", errors.New("only on Windows") }
func pickMap(string) (string, error)            { return "", errors.New("only on Windows") }
