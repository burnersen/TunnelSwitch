// TunnelSwitch (https://github.com/burnersen/TunnelSwitch)
// Copyright (C) 2026 burnersen
// SPDX-License-Identifier: GPL-3.0-only

// TunnelSwitch opens an SSH tunnel to a server of yours at the flick of a
// switch and gives you an address for the browser: what uses it reaches the
// internet from the server, everything else on the computer stays as it is.
//
// Where things are (template go-tray of the dev-starterkit):
//
//	main.go             start, flags, exit codes; os.Exit is only here
//	app.go              what the program can do, for page and icon alike
//	tunnel.go           one tunnel: connect, watch, connect again, services
//	sshconn.go          one SSH connection: server key, sign in, key files
//	proxy.go            the address for the browser: SOCKS5 and HTTP on one port
//	setup.go            the tunnel user on the server: make and remove it
//	browser.go          a browser window with a profile of its own
//	store.go            servers and settings (JSON), all checks of input
//	page.go             the web server of the page, one address per action
//	webguard.go         who may use it: only browsers of the same user
//	sameuser_*.go       which user opened a connection
//	ui/                 the page; ui/i18n.js holds all German texts
//	updater.go update.go    looks for a new version and puts it in place
//	texts.go            English source texts, German from ui/i18n.js
//	icon.go             the icon with its coloured dot (no Windows, testable)
//	tray_windows.go     icon, menu, notifications, message loop
//	os_windows.go       browsers, Remote Desktop, terminal, system language
//	secret_windows.go   passwords and keys sealed for the Windows account
//	autostart_windows.go "Start with Windows" without admin rights
//	win32_windows.go win32types.go  the Windows API, sizes checked by a test
//	tray_other.go os_other.go       stand-ins, so everything else runs on Linux
//	errors.go output.go logging.go paths.go files.go   shared with the kit
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"strings"
	"time"
)

// version is set by the release build with
//
//	go build -ldflags "-X main.version=1.2.3"
//
// Built locally it is "dev". Never change it by hand: the version is only in the tag.
var version = "dev"

const (
	appName = "TunnelSwitch" // for users, file names on Windows
	appID   = "tunnelswitch" // lower case: log file, Linux paths
)

// instanceID keeps the program from running twice. Never change it, or a
// new version will not find an old one that is still running.
const instanceID = "TunnelSwitch-7b24efaf-0605-45cf-bc9d-a85f655ce123"

// Exit codes. They are part of the interface (CI, scripts); README and help
// list them. Own codes from 10.
const (
	exitOK    = 0 // all done
	exitError = 1 // something went wrong, the message says what to do
	exitUsage = 2 // wrong call: unknown flag, extra argument
)

func main() {
	args := os.Args[1:]
	// Without flags this is a tray program without a console. With a flag
	// (-version, -check) the answer should reach the console it was started from.
	if len(args) > 0 {
		attachParentConsole()
	}
	os.Exit(run(args, os.Stdout, os.Stderr))
}

type options struct {
	showVersion bool
	debug       bool
	check       bool   // -check: check the settings, change nothing, end
	smoke       bool   // -smoketest: start the tray and end by itself after a few seconds (CI)
	afterUpdate int    // -after-update: the process of the version before
	connect     string // -connect: tunnels that were on before the update
	autostart   bool   // -autostart: started by Windows, do not open the page
}

// run is main without os.Exit: cleanup always runs, and tests call it with
// their own arguments and writers.
func run(args []string, stdout, stderr io.Writer) (code int) {
	opts, flagErr := parseFlags(args, stderr)

	// In tray mode there is no console. What would be on screen is
	// collected and shown as a message box at the end, but only on an
	// error. Never a box in the smoke test (CI): nobody clicks OK there.
	trayMode := flagErr == nil && !opts.showVersion && !opts.check
	var box bytes.Buffer
	out := newOutput(stdout, stderr, translatorFor(langAuto))
	if trayMode && !opts.smoke {
		out = newOutput(&box, &box, translatorFor(langAuto))
		defer func() {
			if code != exitOK && box.Len() > 0 {
				showMessageBox(strings.TrimSpace(box.String()))
			}
		}()
	}

	logger := slog.New(slog.DiscardHandler)
	// Must come after the message box: defers run backwards, so catchCrash
	// sets the code first and the box shows the message after it.
	defer catchCrash(out, &logger, &code)

	if errors.Is(flagErr, flag.ErrHelp) {
		return exitOK
	}
	if flagErr != nil {
		return finish(out, logger, "", flagErr)
	}
	if opts.showVersion {
		fmt.Fprintf(stdout, "%s %s\n", appName, version)
		return exitOK
	}

	paths, err := defaultPaths()
	if err != nil {
		return finish(out, logger, "", err)
	}
	level := slog.LevelInfo
	if opts.debug {
		level = slog.LevelDebug
	}
	l, closeLog, err := openLog(paths.LogFile, level)
	if err != nil {
		// It works without a log too.
		out.Warn(out.tr.T("There is no log file, the program continues without one") + ": " + err.Error())
	} else {
		logger = l
		defer closeLog()
	}
	logger.Info("start", "version", version, "args", args)

	if opts.check {
		return checkStore(out, logger, paths)
	}

	if opts.afterUpdate > 0 {
		if err := waitForExit(opts.afterUpdate, 30*time.Second); err != nil {
			logger.Warn("after the update", "err", err)
		}
	}
	st, warning, err := openStore(paths.ConfigFile, time.Now())
	if err != nil {
		return finish(out, logger, paths.LogFile, err)
	}
	out.tr = translatorFor(st.get().Language)
	a := newApp(logger, paths, st)
	defer a.closeAll()
	err = runTray(trayOptions{app: a, smoke: opts.smoke, openPage: !opts.autostart && !opts.smoke && st.get().pageAtStart(), warning: warning, connect: strings.Split(opts.connect, ","), updated: opts.afterUpdate > 0})
	return finish(out, logger, paths.LogFile, err)
}

func parseFlags(args []string, stderr io.Writer) (options, error) {
	var opts options
	set := flag.NewFlagSet(appName, flag.ContinueOnError)
	set.SetOutput(stderr)
	set.BoolVar(&opts.showVersion, "version", false, "show the version and end")
	set.BoolVar(&opts.debug, "debug", false, "write more details to the log")
	set.BoolVar(&opts.check, "check", false, "check the list of servers (changes nothing) and end")
	set.BoolVar(&opts.autostart, "autostart", false, "start without opening the page (used by Start with Windows)")
	set.BoolVar(&opts.smoke, "smoketest", false, "start and end by itself after a few seconds (for the CI)")
	set.IntVar(&opts.afterUpdate, "after-update", 0, "wait for this process to end first (used by an update)")
	set.StringVar(&opts.connect, "connect", "", "connect these servers as well (used by an update)")
	set.Usage = func() {
		fmt.Fprintf(stderr, "%s %s\n\nUsage:\n  %s [flags]\n\nWithout flags %s starts in the notification area of the taskbar.\n\nFlags:\n", appName, version, appName, appName)
		set.PrintDefaults()
		fmt.Fprint(stderr, "\nExit codes:\n  0 all done\n  1 something went wrong (the message says what to do)\n  2 wrong call\n")
	}
	if err := set.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return opts, err
		}
		// The flag package has already printed the problem and the help.
		return opts, usageError("")
	}
	if set.NArg() > 0 {
		set.Usage()
		return opts, usageError("Unknown argument: " + set.Arg(0))
	}
	return opts, nil
}

// checkStore reads the list of servers without writing anything.
func checkStore(out *output, logger *slog.Logger, paths appPaths) int {
	raw, err := os.ReadFile(paths.ConfigFile)
	if errors.Is(err, fs.ErrNotExist) {
		out.OK("No servers yet: " + paths.ConfigFile)
		return exitOK
	}
	if err != nil {
		return finish(out, logger, paths.LogFile, fileError(err, paths.ConfigFile))
	}
	data := defaultSettings()
	if err := json.Unmarshal(raw, &data); err != nil {
		out.Error("The list of servers is damaged: " + paths.ConfigFile)
		return exitError
	}
	for _, s := range data.Servers {
		if err := checkServer(s, data.Servers); err != nil {
			return finish(out, logger, paths.LogFile, err)
		}
	}
	out.OK(fmt.Sprintf("All fine, %d servers: %s", len(data.Servers), paths.ConfigFile))
	return exitOK
}
