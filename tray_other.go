// TunnelSwitch (https://github.com/burnersen/TunnelSwitch)
// Copyright (C) 2026 burnersen
// SPDX-License-Identifier: GPL-3.0-only

//go:build !windows

// Stand-in for other systems, for development and tests: the program runs
// in the terminal without an icon and says where its page is.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"
)

type trayOptions struct {
	app      *app
	smoke    bool
	openPage bool
	warning  error
	connect  []string // on before an update
	updated  bool
}

func runTray(opts trayOptions) error {
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(stop)
	page, err := startPage(opts.app, func() { stop <- os.Interrupt })
	if err != nil {
		return err
	}
	defer page.close()
	if opts.warning != nil {
		opts.app.logger.Warn("list of servers", "err", opts.warning)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if !opts.smoke {
		go page.updates.watch(ctx)
	}
	if opts.smoke {
		time.AfterFunc(500*time.Millisecond, func() { stop <- os.Interrupt })
	} else {
		fmt.Println(page.address())
	}
	go opts.app.startAll(opts.connect)
	<-stop
	return nil
}

func attachParentConsole() {}

// showMessageBox: without Windows there is no message box.
func showMessageBox(text string) { fmt.Fprintln(os.Stderr, text) }

func autostartEnabled() bool { return false }

func setAutostart(bool) error { return errOnlyWindows() }
