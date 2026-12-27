// TunnelSwitch (https://github.com/burnersen/TunnelSwitch)
// Copyright (C) 2026 burnersen
// SPDX-License-Identifier: GPL-3.0-only

// Errors: what the user sees, what goes to the log, and the one place where
// they are shown.
package main

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"runtime/debug"
)

// UserError is an error the user can act on.
//
//	Msg  what happened, in plain words ("Nothing answers at %s"), the
//	     English source text; ui/i18n.js holds its German line
//	Args what goes into the %s of Msg, never translated
//	Hint what the user can do about it ("Check the port.")
//	Err  the technical cause: goes to the log and stays reachable for
//	     errors.Is and errors.As, but is never the headline
type UserError struct {
	Msg  string
	Args []any
	Hint string
	Err  error
}

// message is Msg in the language of the user, with its arguments.
func (e *UserError) message(tr translator) string { return sprintf(tr.T(e.Msg), e.Args...) }

func (e *UserError) Error() string {
	msg := sprintf(e.Msg, e.Args...)
	if e.Err == nil {
		return msg
	}
	return msg + ": " + e.Err.Error()
}

func (e *UserError) Unwrap() error { return e.Err }

// userError wraps err with a message and a hint for the user. args fill
// the %s in msg. Both texts are literal and need a German line in
// ui/i18n.js (TestEveryTextIsTranslated).
func userError(err error, msg, hint string, args ...any) error {
	return &UserError{Msg: msg, Args: args, Hint: hint, Err: err}
}

func sprintf(format string, args ...any) string {
	if len(args) == 0 {
		return format
	}
	return fmt.Sprintf(format, args...)
}

// usageError marks a wrong call (exit code 2). The text may be empty when
// the flag package has already explained the problem.
type usageError string

func (e usageError) Error() string { return string(e) }

// fileError explains the usual file problems in words a user can act on.
func fileError(err error, path string) error {
	switch {
	case errors.Is(err, fs.ErrPermission):
		return userError(err, "No permission for the file %s", "Check that you may access it, or that no other program has it open.", path)
	default:
		return userError(err, "Cannot read or write the file %s", "Try again. If it keeps failing, the log file has the details.", path)
	}
}

// finish turns the result of a run into the exit code and tells the user
// what happened. It is the one place where errors are shown: below it,
// errors are only returned (with context).
func finish(out *output, logger *slog.Logger, logFile string, err error) int {
	if err == nil {
		logger.Info("done")
		return exitOK
	}
	var usage usageError
	if errors.As(err, &usage) {
		if usage != "" {
			out.Error(string(usage))
		}
		return exitUsage
	}
	var ue *UserError
	if errors.As(err, &ue) {
		out.Error(ue.message(out.tr))
		if ue.Hint != "" {
			out.Hint(out.tr.T(ue.Hint))
		}
		logger.Error(sprintf(ue.Msg, ue.Args...), causeAttr(ue.Err)...)
		return exitError
	}
	// Not explained yet: show it anyway (never stay silent), point to the log.
	out.Error(out.tr.T("Something went wrong") + ": " + err.Error())
	if logFile != "" {
		out.Hint(out.tr.T("Details are in the log file") + ": " + logFile)
	}
	logger.Error("unexpected error", "err", err)
	return exitError
}

// causeAttr is the technical cause as a log field, or nothing.
func causeAttr(err error) []any {
	if err == nil {
		return nil
	}
	return []any{"cause", err.Error()}
}

// errorText is an error as one or two sentences for a notification.
func errorText(tr translator, err error) string {
	var ue *UserError
	if errors.As(err, &ue) {
		if ue.Hint != "" {
			return ue.message(tr) + ". " + tr.T(ue.Hint)
		}
		return ue.message(tr) + "."
	}
	return err.Error()
}

// catchCrash turns a panic into a message and exit code 1. It must be the
// first defer in run (after the message box) so it sees every panic.
func catchCrash(out *output, logger **slog.Logger, code *int) {
	r := recover()
	if r == nil {
		return
	}
	(*logger).Error("crash", "panic", fmt.Sprint(r), "stack", string(debug.Stack()))
	out.Error(sprintf(out.tr.T("TunnelSwitch stopped because of an internal error: %v"), r))
	out.Hint(out.tr.T("The details are in the log. Just start it again."))
	*code = exitError
}

// shorten cuts text for places with little room.
func shorten(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-3]) + "..."
}
