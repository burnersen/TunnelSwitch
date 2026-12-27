// TunnelSwitch (https://github.com/burnersen/TunnelSwitch)
// Copyright (C) 2026 burnersen
// SPDX-License-Identifier: GPL-3.0-only

// Text output for the console (-version, -check) and, collected, for the
// message box on a start error in tray mode.
package main

import (
	"fmt"
	"io"
)

// output is everything the user reads as text. Results on stdout, warnings
// and errors on stderr. No colours: this is a window program, the console
// is a bonus.
//
// The log is separate (logging.go): here is what the user can do, in the
// log what exactly happened.
type output struct {
	stdout, stderr io.Writer
	tr             translator
}

func newOutput(stdout, stderr io.Writer, tr translator) *output {
	return &output{stdout: stdout, stderr: stderr, tr: tr}
}

// OK reports something done.
func (o *output) OK(msg string) { fmt.Fprintf(o.stdout, "[OK] %s\n", msg) }

// Info is neutral information.
func (o *output) Info(msg string) { fmt.Fprintf(o.stdout, "[INFO] %s\n", msg) }

// Warn: not as intended, but it goes on.
func (o *output) Warn(msg string) { fmt.Fprintf(o.stderr, "[WARN] %s\n", msg) }

// Error: something failed. A Hint follows where there is one.
func (o *output) Error(msg string) { fmt.Fprintf(o.stderr, "[ERROR] %s\n", msg) }

// Hint says what the user can do, indented below the error.
func (o *output) Hint(msg string) { fmt.Fprintf(o.stderr, "        %s\n", msg) }
