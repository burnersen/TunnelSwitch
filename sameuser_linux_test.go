// TunnelSwitch (https://github.com/burnersen/TunnelSwitch)
// Copyright (C) 2026 burnersen
// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
)

// Another user of the computer stays out, whatever the address. (On Windows
// the CI does the same with a real second account.)
func TestOtherUsersStayOut(t *testing.T) {
	if os.Getuid() != 0 {
		t.Skip("needs root to be somebody else")
	}
	curl, err := exec.LookPath("curl")
	if err != nil {
		t.Skip(err)
	}
	p, _ := openTestPage(t, testApp(t))
	for uid, want := range map[uint32]string{0: "200", 65534: "403"} {
		cmd := exec.Command(curl, "-s", "--noproxy", "*", "-w", "%{http_code}", "-o", "/dev/null", p.address())
		cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uid, Gid: uid}}
		if out, err := cmd.CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != want {
			t.Errorf("user %d: %s %v, want %s", uid, out, err, want)
		}
	}
}
