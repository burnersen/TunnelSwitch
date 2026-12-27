// TunnelSwitch (https://github.com/burnersen/TunnelSwitch)
// Copyright (C) 2026 burnersen
// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"bytes"
	"errors"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newLocalListener() (net.Listener, error) { return net.Listen("tcp4", "127.0.0.1:0") }

// runApp runs the program as a whole with its own folder (06, T3).
func runApp(t *testing.T, home string, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	t.Setenv(homeEnv, home)
	var o, e bytes.Buffer
	code = run(args, &o, &e)
	return code, o.String(), e.String()
}

func TestVersion(t *testing.T) {
	code, out, _ := runApp(t, t.TempDir(), "-version")
	if code != exitOK || out != appName+" dev\n" {
		t.Fatalf("code %d, out %q", code, out)
	}
}

func TestWrongCallIsExitCode2(t *testing.T) {
	if code, _, _ := runApp(t, t.TempDir(), "-nonsense"); code != exitUsage {
		t.Fatalf("code %d, want %d", code, exitUsage)
	}
	if code, _, errOut := runApp(t, t.TempDir(), "extra"); code != exitUsage || !strings.Contains(errOut, "Unknown argument: extra") {
		t.Fatalf("code %d, %q", code, errOut)
	}
}

func TestCheckChangesNothing(t *testing.T) {
	home := t.TempDir()
	file := filepath.Join(home, appName+".json")
	if code, out, errOut := runApp(t, home, "-check"); code != exitOK || !strings.Contains(out, "No servers yet") {
		t.Fatalf("code %d\n%s%s", code, out, errOut)
	}
	if _, err := os.Stat(file); err == nil {
		t.Error("-check created the list")
	}
	if err := os.WriteFile(file, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := runApp(t, home, "-check"); code != exitError || !strings.Contains(errOut, "damaged") {
		t.Fatalf("code %d, %q", code, errOut)
	}
	if raw, _ := os.ReadFile(file); string(raw) != "{" {
		t.Error("-check changed the list")
	}
}

func TestSmokeStartsAndEnds(t *testing.T) {
	if isWindows() {
		t.Skip("the real tray runs in the CI smoke test")
	}
	if code, _, errOut := runApp(t, t.TempDir(), "-smoketest"); code != exitOK {
		t.Fatalf("code %d, %q", code, errOut)
	}
}

func TestUserErrorKeepsCause(t *testing.T) {
	cause := errors.New("technical")
	err := userError(cause, "No answer from %s", "Try again.", "x")
	var o, e bytes.Buffer
	if code := finish(newOutput(&o, &e, translator{langEN}), slog.New(slog.DiscardHandler), "", err); code != exitError {
		t.Fatalf("code %d", code)
	}
	if !errors.Is(err, cause) || !strings.HasPrefix(e.String(), "[ERROR] No answer from x\n") || !strings.Contains(e.String(), "Try again.") {
		t.Fatalf("%q", e.String())
	}
}

func TestCrashBecomesExitCode(t *testing.T) {
	var o, e bytes.Buffer
	logger := slog.New(slog.DiscardHandler)
	code := func() (code int) {
		defer catchCrash(newOutput(&o, &e, translator{langEN}), &logger, &code)
		panic("boom")
	}()
	if code != exitError || !strings.Contains(e.String(), "internal error: boom") {
		t.Fatalf("code %d, %q", code, e.String())
	}
}
