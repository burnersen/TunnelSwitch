// TunnelSwitch (https://github.com/burnersen/TunnelSwitch)
// Copyright (C) 2026 burnersen
// SPDX-License-Identifier: GPL-3.0-only

package main

// Building block "update" (kit 08-security.md S5, S13): the versions, the
// checksums and the swap of the files. What is done with them: updater.go.

import (
	"bufio"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

type semver struct {
	nums [3]int
	pre  string // "" for a release; 1.2.0-rc1 comes before 1.2.0
}

func parseVersion(s string) (semver, bool) {
	var v semver
	core, pre, _ := strings.Cut(strings.TrimPrefix(s, "v"), "-")
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return v, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return v, false
		}
		v.nums[i] = n
	}
	v.pre = pre
	return v, true
}

// compareVersions is -1, 0 or 1 like strings.Compare; ok is false when one
// of them is no version. Pre-releases are compared as text (rc1 < rc2).
func compareVersions(a, b string) (int, bool) {
	va, okA := parseVersion(a)
	vb, okB := parseVersion(b)
	if !okA || !okB {
		return 0, false
	}
	for i := range va.nums {
		if va.nums[i] != vb.nums[i] {
			if va.nums[i] < vb.nums[i] {
				return -1, true
			}
			return 1, true
		}
	}
	switch {
	case va.pre == vb.pre:
		return 0, true
	case va.pre == "":
		return 1, true
	case vb.pre == "":
		return -1, true
	}
	return strings.Compare(va.pre, vb.pre), true
}

// parseSums reads SHA256SUMS.txt ("<hex>  <name>" or "<hex> *<name>").
func parseSums(text string) map[string]string {
	sums := map[string]string{}
	sc := bufio.NewScanner(strings.NewReader(text))
	for sc.Scan() {
		hash, name, ok := strings.Cut(strings.TrimSpace(sc.Text()), " ")
		if !ok || len(hash) != 64 {
			continue
		}
		if _, err := hex.DecodeString(hash); err != nil {
			continue
		}
		sums[strings.TrimPrefix(strings.TrimSpace(name), "*")] = strings.ToLower(hash)
	}
	return sums
}

// checkStartsArgs are the arguments for the test start (a test changes them).
var checkStartsArgs = []string{"-version"}

// checkStarts runs the new file once with -version: it must start and name
// the version it claims to be.
func checkStarts(ctx context.Context, path, wantVersion string) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, checkStartsArgs...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("the new file does not start (%w): %s", err, strings.TrimSpace(string(out)))
	}
	if !strings.Contains(string(out), wantVersion) {
		return fmt.Errorf("the new file says %q, expected version %s", strings.TrimSpace(string(out)), wantVersion)
	}
	return nil
}

// swapInNew puts fresh in the place of current and keeps current as
// current.bak. If the second step fails, the old file goes back at once: a
// half done swap must never leave the user without a program.
func swapInNew(current, fresh string) error {
	bak := current + ".bak"
	if err := os.Remove(bak); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove the old backup %s: %w", bak, err)
	}
	if err := os.Rename(current, bak); err != nil {
		return fmt.Errorf("keep %s as a backup: %w", current, err)
	}
	if err := os.Rename(fresh, current); err != nil {
		if back := os.Rename(bak, current); back != nil {
			return fmt.Errorf("put the new file in place: %w; and putting the old one back failed too: %v (it is %s now)", err, back, bak)
		}
		return fmt.Errorf("put the new file in place (the old one is back): %w", err)
	}
	return nil
}

// restoreBackup swaps current and current.bak, so "bring back the old
// version" can be undone the same way.
func restoreBackup(current string) error {
	bak, tmp := current+".bak", current+".swap"
	if _, err := os.Stat(bak); err != nil {
		return fmt.Errorf("no backup to bring back: %w", err)
	}
	if err := os.Rename(current, tmp); err != nil {
		return fmt.Errorf("move %s aside: %w", current, err)
	}
	if err := os.Rename(bak, current); err != nil {
		if back := os.Rename(tmp, current); back != nil {
			return fmt.Errorf("bring back the backup: %w; and putting the current one back failed too: %v (it is %s now)", err, back, tmp)
		}
		return fmt.Errorf("bring back the backup: %w", err)
	}
	return os.Rename(tmp, bak)
}
