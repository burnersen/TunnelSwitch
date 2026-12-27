//go:build windows

// TunnelSwitch (https://github.com/burnersen/TunnelSwitch)
// Copyright (C) 2026 burnersen
// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"fmt"
	"syscall"
	"time"
)

// waitForExit waits until the process pid has ended (the old version after
// an update), at most timeout. A process that is gone already is fine.
func waitForExit(pid int, timeout time.Duration) error {
	const synchronize = 0x00100000
	h, err := syscall.OpenProcess(synchronize, false, uint32(pid))
	if err != nil {
		return nil // gone already
	}
	defer syscall.CloseHandle(h) // ignore: closing a handle after use
	ev, err := syscall.WaitForSingleObject(h, uint32(timeout/time.Millisecond))
	if err != nil {
		return fmt.Errorf("wait for the old version (process %d): %w", pid, err)
	}
	if ev != syscall.WAIT_OBJECT_0 {
		return fmt.Errorf("the old version (process %d) still runs after %s", pid, timeout)
	}
	return nil
}
