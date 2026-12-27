// TunnelSwitch (https://github.com/burnersen/TunnelSwitch)
// Copyright (C) 2026 burnersen
// SPDX-License-Identifier: GPL-3.0-only

// What only Windows can answer or start: browsers, Remote Desktop, a
// terminal, the language of the system, the clipboard.
package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"time"
	"unsafe"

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

// machineID is the number Windows gave itself when it was installed. It
// never leaves the computer, only a hash with other things in it does.
func machineID() string {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Cryptography`, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return ""
	}
	defer k.Close()
	id, _, _ := k.GetStringValue("MachineGuid") // ignore: empty then, the name of the computer still tells
	return id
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

const (
	cfUnicodeText = 13
	gmemMoveable  = 0x0002
)

// copyText puts text into the clipboard; hwnd is a window of this thread.
func copyText(hwnd uintptr, text string) error {
	// Another program may hold the clipboard for a moment.
	var r uintptr
	var err error
	for range 10 {
		if r, _, err = procOpenClipboard.Call(hwnd); r != 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if r == 0 {
		return fmt.Errorf("OpenClipboard: %w", err)
	}
	defer procCloseClipboard.Call()
	if r, _, err := procEmptyClipboard.Call(); r == 0 {
		return fmt.Errorf("EmptyClipboard: %w", err)
	}
	utf16, err := windows.UTF16FromString(text)
	if err != nil {
		return err
	}
	size := uintptr(len(utf16)) * unsafe.Sizeof(utf16[0])
	mem, _, err := procGlobalAlloc.Call(gmemMoveable, size)
	if mem == 0 {
		return fmt.Errorf("GlobalAlloc: %w", err)
	}
	place, _, err := procGlobalLock.Call(mem)
	if place == 0 {
		procGlobalFree.Call(mem)
		return fmt.Errorf("GlobalLock: %w", err)
	}
	procRtlMoveMemory.Call(place, uintptr(unsafe.Pointer(&utf16[0])), size)
	procGlobalUnlock.Call(mem)
	if r, _, err := procSetClipboardData.Call(cfUnicodeText, mem); r == 0 {
		procGlobalFree.Call(mem) // else it belongs to Windows now
		return fmt.Errorf("SetClipboardData: %w", err)
	}
	return nil
}
