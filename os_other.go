// TunnelSwitch (https://github.com/burnersen/TunnelSwitch)
// Copyright (C) 2026 burnersen
// SPDX-License-Identifier: GPL-3.0-only

//go:build !windows

// Stand-ins, so the logic, the page and their tests run under Linux. There
// is no release for Linux: secrets here are only as safe as the file.
package main

import (
	"encoding/base64"
	"errors"
	"os"
	"os/exec"
	"strings"
	"syscall"
)

var wsaConnRefused error = syscall.ECONNREFUSED

func systemLanguage() string {
	if strings.HasPrefix(os.Getenv("LANG"), "de") {
		return langDE
	}
	return langEN
}

// machineID: the tests tell places apart by their folders.
func machineID() string { return "" }

func seal(plain []byte) (string, error) {
	return "plain:" + base64.StdEncoding.EncodeToString(plain), nil
}

func unseal(sealed string) ([]byte, error) {
	raw, ok := strings.CutPrefix(sealed, "plain:")
	if !ok {
		return nil, errors.New("sealed on another computer")
	}
	return base64.StdEncoding.DecodeString(raw)
}

func findBrowsers() []browser {
	var out []browser
	for id := range knownBrowsers {
		if exe, err := exec.LookPath(id); err == nil {
			if b, ok := browserFrom(exe); ok {
				out = append(out, b)
			}
		}
	}
	return sortBrowsers(out)
}

func startProgram(exe string, args ...string) error {
	cmd := exec.Command(exe, args...)
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait() // reap; the program lives on its own
	return nil
}

func openURL(url string) error { return startProgram("xdg-open", url) }

func errOnlyWindows() error {
	return userError(nil, "This only works on Windows", "Use the address in the program you need it for.")
}

func startRemoteDesktop(string) error         { return errOnlyWindows() }
func startTerminal(string, string, int) error { return errOnlyWindows() }
