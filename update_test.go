// TunnelSwitch (https://github.com/burnersen/TunnelSwitch)
// Copyright (C) 2026 burnersen
// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCompareVersions(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
	}{
		{"1.2.3", "1.2.3", 0}, {"1.2.3", "1.2.4", -1}, {"1.10.0", "1.9.0", 1}, {"2.0.0", "1.99.99", 1},
		{"1.2.0-rc1", "1.2.0", -1}, {"1.2.0-rc2", "1.2.0-rc1", 1}, {"v1.2.3", "1.2.3", 0},
	} {
		if got, ok := compareVersions(c.a, c.b); !ok || got != c.want {
			t.Errorf("compareVersions(%s, %s) = %d, %v", c.a, c.b, got, ok)
		}
	}
	if _, ok := compareVersions("1.2", "1.2.0"); ok {
		t.Error("1.2 is no version of three numbers")
	}
}

func TestParseSums(t *testing.T) {
	a, b := strings.Repeat("a", 64), strings.Repeat("B", 64)
	sums := parseSums(a + "  Name.exe\n" + b + " *Name-arm64.exe\nnot a line\n\n")
	if sums["Name.exe"] != a || sums["Name-arm64.exe"] != strings.ToLower(b) || len(sums) != 2 {
		t.Fatalf("%v", sums)
	}
}

func TestSwapKeepsTheOldFileAndCanBeUndone(t *testing.T) {
	dir := t.TempDir()
	current, fresh := filepath.Join(dir, "Name.exe"), filepath.Join(dir, "Name.exe.part")
	writeText(t, current, "old")
	writeText(t, fresh, "new")
	if err := swapInNew(current, fresh); err != nil {
		t.Fatal(err)
	}
	if readText(t, current) != "new" || readText(t, current+".bak") != "old" {
		t.Fatal("after the swap the new file must be in place and the old one the backup")
	}
	if err := restoreBackup(current); err != nil {
		t.Fatal(err)
	}
	if readText(t, current) != "old" || readText(t, current+".bak") != "new" {
		t.Fatal("restoreBackup must swap both, so it can be undone")
	}
}

func TestSwapPutsTheOldFileBackWhenTheNewOneIsMissing(t *testing.T) {
	dir := t.TempDir()
	current := filepath.Join(dir, "Name.exe")
	writeText(t, current, "old")
	if err := swapInNew(current, filepath.Join(dir, "missing.part")); err == nil {
		t.Fatal("want an error")
	}
	if readText(t, current) != "old" {
		t.Fatal("the old file must be back in place")
	}
}

func TestWaitForExit(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	if err := waitForExit(cmd.ProcessState.Pid(), time.Second); err != nil {
		t.Fatalf("an ended process: %v", err)
	}
	if err := waitForExit(os.Getpid(), 200*time.Millisecond); err == nil {
		t.Fatal("this process still runs: want an error after the timeout")
	}
}

// The new file in TestCheckStarts is this test program, started with
// KIT_UPDATE_HELPER=<version>; it prints the version like -version would.
func TestUpdateHelper(t *testing.T) {
	v := os.Getenv("KIT_UPDATE_HELPER")
	if v == "" {
		t.Skip("only runs as the child of TestCheckStarts")
	}
	fmt.Println("TunnelSwitch " + v)
	os.Exit(0)
}

func TestCheckStarts(t *testing.T) {
	old := checkStartsArgs
	checkStartsArgs = []string{"-test.run=^TestUpdateHelper$"}
	defer func() { checkStartsArgs = old }()
	t.Setenv("KIT_UPDATE_HELPER", "1.4.0")
	if err := checkStarts(context.Background(), os.Args[0], "1.4.0"); err != nil {
		t.Fatal(err)
	}
	if err := checkStarts(context.Background(), os.Args[0], "1.5.0"); err == nil {
		t.Fatal("a file that names another version must fail")
	}
	if err := checkStarts(context.Background(), filepath.Join(t.TempDir(), "missing.exe"), "1.4.0"); err == nil {
		t.Fatal("a file that does not start must fail")
	}
}

func writeText(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readText(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
