// TunnelSwitch (https://github.com/burnersen/TunnelSwitch)
// Copyright (C) 2026 burnersen
// SPDX-License-Identifier: GPL-3.0-only

// The Windows API structs must be exactly as large as in the Windows
// headers. Valid for 64 bit; the template does not build 32 bit.
package main

import (
	"testing"
	"unsafe"
)

func TestWin32StructSizes(t *testing.T) {
	if unsafe.Sizeof(uintptr(0)) != 8 {
		t.Skip("64 bit only")
	}
	cases := []struct {
		name string
		got  uintptr
		want uintptr
	}{
		{"NOTIFYICONDATAW", unsafe.Sizeof(notifyIconData{}), 976},
		{"WNDCLASSEXW", unsafe.Sizeof(wndClassEx{}), 80},
		{"MSG", unsafe.Sizeof(winMsg{}), 48},
	}
	for _, c := range cases {
		if c.got != c.want {
			t.Errorf("%s: %d bytes, Windows expects %d", c.name, c.got, c.want)
		}
	}
	// Fields whose place Windows checks: the notification text.
	var n notifyIconData
	if off := unsafe.Offsetof(n.szInfo); off != 304 {
		t.Errorf("szInfo at %d, want 304", off)
	}
	if off := unsafe.Offsetof(n.hBalloonIcon); off != 968 {
		t.Errorf("hBalloonIcon at %d, want 968", off)
	}
}
