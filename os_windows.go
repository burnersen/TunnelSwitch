// TunnelSwitch (https://github.com/burnersen/TunnelSwitch)
// Copyright (C) 2026 burnersen
// SPDX-License-Identifier: GPL-3.0-only

// What only Windows can answer or start: browsers, Remote Desktop, a
// terminal, the language of the system.
package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// wsaConnRefused: Windows has its own number for a refused connection.
var wsaConnRefused error = windows.WSAECONNREFUSED

const langGerman = 0x07 // LANG_GERMAN, the primary language

func systemLanguage() string {
	if id, _, _ := procGetUserDefaultUILanguage.Call(); id&0x3FF == langGerman {
		return langDE
	}
	return langEN
}

// findBrowsers reads the list Windows offers for the standard browser.
func findBrowsers() []browser {
	var out []browser
	for _, p := range []struct {
		root registry.Key
		path string
	}{
		{registry.CURRENT_USER, `SOFTWARE\Clients\StartMenuInternet`},
		{registry.LOCAL_MACHINE, `SOFTWARE\Clients\StartMenuInternet`},
		{registry.LOCAL_MACHINE, `SOFTWARE\WOW6432Node\Clients\StartMenuInternet`},
	} {
		k, err := registry.OpenKey(p.root, p.path, registry.ENUMERATE_SUB_KEYS)
		if err != nil {
			continue // not every place exists
		}
		names, _ := k.ReadSubKeyNames(-1) // an unreadable list is an empty one
		k.Close()
		for _, name := range names {
			c, err := registry.OpenKey(p.root, p.path+`\`+name+`\shell\open\command`, registry.QUERY_VALUE)
			if err != nil {
				continue
			}
			command, _, err := c.GetStringValue("")
			c.Close()
			if err != nil {
				continue
			}
			b, ok := browserFrom(exeOf(command))
			if !ok {
				continue
			}
			if _, err := os.Stat(b.exe); err == nil { // else left behind by one that was removed
				out = append(out, b)
			}
		}
	}
	return sortBrowsers(out)
}

// startProgram starts a program that lives on by itself.
func startProgram(exe string, args ...string) error {
	return startCommand(exec.Command(exe, args...))
}

func startCommand(cmd *exec.Cmd) error {
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait() // only to give the handle back
	return nil
}

func openURL(url string) error {
	return startProgram(system32("rundll32.exe"), "url.dll,FileProtocolHandler", url)
}

func startRemoteDesktop(address string) error {
	if err := startProgram(system32("mstsc.exe"), "/v:"+address); err != nil {
		return userError(err, "Remote Desktop could not be started", "Start it by hand and type in the address.")
	}
	return nil
}

// startTerminal opens a console window with ssh. It goes through cmd /k, so
// the window stays open and shows why ssh ended. user and host were checked
// (reUser, validHost): nothing in them means anything to cmd.
func startTerminal(user, host string, port int) error {
	if !reUser.MatchString(user) || !validHost(host) || !validPort(port) {
		return errors.New("login not fit for a command line")
	}
	ssh := system32(`OpenSSH\ssh.exe`)
	if _, err := os.Stat(ssh); err != nil {
		return userError(err, "Windows has no SSH here", "Add it in the settings of Windows under Optional features: OpenSSH client.")
	}
	cmd := exec.Command(system32("cmd.exe"), "/k", "ssh", "-p", strconv.Itoa(port), user+"@"+host)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_CONSOLE}
	return startCommand(cmd)
}

func system32(name string) string {
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		return name
	}
	return filepath.Join(dir, name)
}
