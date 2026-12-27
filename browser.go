// TunnelSwitch (https://github.com/burnersen/TunnelSwitch)
// Copyright (C) 2026 burnersen
// SPDX-License-Identifier: GPL-3.0-only

// A browser window that goes through the tunnel: any installed browser, with
// a profile of its own, so the normal one stays as it is and logins made
// here stay here.
package main

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// browser is one that is installed.
type browser struct {
	ID    string // the name of its exe in lower case, "chrome"
	Name  string
	gecko bool // Firefox and its relatives
	exe   string
}

// knownBrowsers: how each one is started differs, so only these are
// offered. Any other browser works with the address typed in by hand.
var knownBrowsers = map[string]struct {
	name  string
	gecko bool
}{
	"chrome":    {"Chrome", false},
	"msedge":    {"Edge", false},
	"brave":     {"Brave", false},
	"vivaldi":   {"Vivaldi", false},
	"chromium":  {"Chromium", false},
	"firefox":   {"Firefox", true},
	"librewolf": {"LibreWolf", true},
	"waterfox":  {"Waterfox", true},
}

// browserFrom makes the entry for an exe, if it is a known one.
func browserFrom(exe string) (browser, bool) {
	base := strings.ReplaceAll(exe, `\`, "/")
	base = strings.ToLower(base[strings.LastIndexByte(base, '/')+1:])
	id := strings.TrimSuffix(base, ".exe")
	k, ok := knownBrowsers[id]
	return browser{ID: id, Name: k.name, gecko: k.gecko, exe: exe}, ok
}

// sortBrowsers orders by name and drops the second entry of the same one.
func sortBrowsers(list []browser) []browser {
	slices.SortStableFunc(list, func(a, b browser) int { return strings.Compare(a.Name, b.Name) })
	return slices.CompactFunc(list, func(a, b browser) bool { return a.ID == b.ID })
}

// exeOf takes the program out of a command line from the registry.
func exeOf(command string) string {
	command = strings.TrimSpace(command)
	if rest, ok := strings.CutPrefix(command, `"`); ok {
		exe, _, _ := strings.Cut(rest, `"`)
		return exe
	}
	if i := strings.Index(strings.ToLower(command), ".exe"); i >= 0 {
		return command[:i+4]
	}
	return command
}

// browserArgs is how b is started for a proxy port with its own profile.
func browserArgs(b browser, profile string, port int, url string) []string {
	var args []string
	if b.gecko {
		// The proxy is in the profile (firefoxPrefs).
		args = []string{"-profile", profile}
	} else {
		args = []string{
			"--user-data-dir=" + profile,
			fmt.Sprintf("--proxy-server=socks5://127.0.0.1:%d", port),
			// Video calls would otherwise show the address of this computer.
			"--force-webrtc-ip-handling-policy=disable_non_proxied_udp",
			"--no-first-run",
			"--no-default-browser-check",
		}
	}
	if url != "" {
		args = append(args, url)
	}
	return args
}

// firefoxPrefs is the user.js of a profile. Firefox reads it at every start.
func firefoxPrefs(port int) string {
	return fmt.Sprintf(`// Written by TunnelSwitch at every start of this browser window.
user_pref("network.proxy.type", 1);
user_pref("network.proxy.socks", "127.0.0.1");
user_pref("network.proxy.socks_port", %d);
user_pref("network.proxy.socks_version", 5);
user_pref("network.proxy.socks_remote_dns", true);
user_pref("network.proxy.http", "");
user_pref("network.proxy.ssl", "");
user_pref("network.proxy.no_proxies_on", "");
user_pref("network.proxy.failover_direct", false);
user_pref("network.trr.mode", 5);
user_pref("media.peerconnection.ice.proxy_only", true);
user_pref("browser.aboutwelcome.enabled", false);
user_pref("browser.shell.checkDefaultBrowser", false);
user_pref("datareporting.policy.dataSubmissionPolicyBypassNotification", true);
`, port)
}

// profileDir is where the browser b keeps what it knows for server id.
func profileDir(root, id string, b browser) string { return filepath.Join(root, id, b.ID) }

// startBrowser opens a window. If one is open for this server already, the
// browser opens another window of the same.
func startBrowser(b browser, root string, s server, url string) error {
	dir := profileDir(root, s.ID, b)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fileError(err, dir)
	}
	if b.gecko {
		file := filepath.Join(dir, "user.js")
		if err := writeFileAtomic(file, []byte(firefoxPrefs(s.ProxyPort)), 0o600); err != nil {
			return fileError(err, file)
		}
	}
	if err := startProgram(b.exe, browserArgs(b, dir, s.ProxyPort, url)...); err != nil {
		return userError(err, "%s could not be started", "Start it by hand and type in the address.", b.Name)
	}
	return nil
}

var reID = regexp.MustCompile(`^[0-9a-f]{12}$`)

// removeProfiles deletes the browser profiles of a removed server, with the
// logins in them. id is checked: this deletes a folder with all it holds.
func removeProfiles(logger *slog.Logger, root, id string) {
	if !reID.MatchString(id) {
		return
	}
	dir := filepath.Join(root, id)
	if err := os.RemoveAll(dir); err != nil && !os.IsNotExist(err) {
		logger.Warn("browser profile not removed, maybe its window is open", "err", err)
	}
}
