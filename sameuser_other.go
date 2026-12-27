//go:build !windows

// TunnelSwitch (https://github.com/burnersen/TunnelSwitch)
// Copyright (C) 2026 burnersen
// SPDX-License-Identifier: GPL-3.0-only

// The stand-in for sameuser_windows.go: Linux has the same table as a file,
// with the user in it.
package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"strconv"
	"strings"
)

func sameUser(client, server netip.AddrPort) (bool, error) {
	table, err := os.ReadFile("/proc/net/tcp")
	if err != nil {
		return false, err
	}
	for _, line := range strings.Split(string(table), "\n") {
		// "0: 0100007F:1F90 0100007F:C350 01 ... uid ..."
		f := strings.Fields(line)
		if len(f) > 7 && f[1] == procEnd(client) && f[2] == procEnd(server) {
			return f[7] == strconv.Itoa(os.Getuid()), nil
		}
	}
	return false, errors.New("connection not in the table")
}

func procEnd(a netip.AddrPort) string {
	ip := a.Addr().As4()
	return fmt.Sprintf("%08X:%04X", binary.NativeEndian.Uint32(ip[:]), a.Port())
}
