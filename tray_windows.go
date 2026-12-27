// TunnelSwitch (https://github.com/burnersen/TunnelSwitch)
// Copyright (C) 2026 burnersen
// SPDX-License-Identifier: GPL-3.0-only

// The icon in the notification area, its menu, notifications and the message
// loop. An invisible window receives everything Windows reports: clicks on
// the icon, a restart of Explorer, a second start of the program.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

// trayOptions comes from run.
type trayOptions struct {
	app      *app
	smoke    bool     // end by itself after smokeDuration (CI)
	openPage bool     // show the page right away
	warning  error    // from reading the list, for a notification
	connect  []string // on before an update
	updated  bool
}

const (
	trayCallback = wmApp + 1 // clicks on the icon arrive as this message
	wmRefresh    = wmApp + 2 // a tunnel changed: icon and tooltip
	trayIconID   = 1

	timerWatch = 1 // keeps the icon there
	timerSmoke = 2 // ends the smoke test

	watchEvery    = 2000 // milliseconds
	smokeDuration = 3000 // milliseconds

	// Menu entries. The servers follow from menuServer on.
	menuOpen      = 9
	menuOpenLog   = 12
	menuAutostart = 13
	menuQuit      = 14
	menuCopyPage  = 15
	menuServer    = 100
	menuCopy      = 1000 // the addresses of the servers, in the same order

	// balloonMax: Windows shows at most 255 characters in a notification.
	balloonMax = 250
)

// tray is the state of the running program. There is exactly one; the
// window procedure reaches it through theTray.
type tray struct {
	logger *slog.Logger
	app    *app
	page   *pageServer
	smoke  bool

	hwnd           uintptr
	icon           uintptr
	taskbarCreated uintptr // message Explorer sends after its restart
	showMessage    uintptr // message of a second start: show the page

	// iconMu guards the icon: notifications also come from other goroutines.
	iconMu    sync.Mutex
	iconAdded bool
	shown     string   // state in the icon now
	pending   *balloon // notification that waits until the icon is there
}

var theTray *tray

type balloon struct {
	title, text string
	warning     bool
}

func runTray(opts trayOptions) error {
	// Window and message loop belong to one thread.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	show, _, _ := procRegisterWindowMessageW.Call(uintptr(unsafe.Pointer(utf16Ptr(instanceID + "-show"))))
	name := utf16Ptr("Local\\" + instanceID)
	mutex, _, lastErr := procCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(name)))
	if mutex != 0 && lastErr == syscall.Errno(errorAlreadyExists) {
		return showRunning(show)
	}
	// The mutex stays open until the process ends: that is the lock.

	t := &tray{logger: opts.app.logger, app: opts.app, smoke: opts.smoke, shown: stateOff, showMessage: show}
	theTray = t
	if err := t.createWindow(); err != nil {
		return userError(err, "TunnelSwitch cannot create its invisible window", "The details are in the log. Just start it again.")
	}
	page, err := startPage(t.app, func() { procPostMessageW.Call(t.hwnd, wmClose, 0, 0) })
	if err != nil {
		return err
	}
	t.page = page
	defer page.close()

	t.icon = makeIcon(stateOff)
	t.addIcon()
	t.app.onChange = func() { procPostMessageW.Call(t.hwnd, wmRefresh, 0, 0) }
	t.app.onEvent = t.notify
	t.app.onAsk = t.ask
	if opts.warning != nil {
		t.logger.Warn("list of servers", "err", opts.warning)
		t.notify(appName, errorText(t.app.tr(), opts.warning), true)
	}
	if opts.openPage {
		go t.firstPage()
	}
	go t.app.startAll(opts.connect)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if !t.smoke {
		go page.updates.watch(ctx)
	}
	if opts.updated {
		t.notify(appName, sprintf(t.app.tr().T("Version %s is running."), version), false)
	}

	procSetTimer.Call(t.hwnd, timerWatch, watchEvery, 0)
	if t.smoke {
		t.smokeCheck()
		procSetTimer.Call(t.hwnd, timerSmoke, smokeDuration, 0)
	}

	var m winMsg
	for {
		r, _, err := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) == -1 {
			t.cleanup()
			return fmt.Errorf("GetMessage: %w", err)
		}
		if r == 0 { // WM_QUIT
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
	t.cleanup()
	return nil
}

// smokeText holds what a wrong length or encoding would break.
const smokeText = "TunnelSwitch 127.0.0.1:1080 äöü"

const windowClass = appName + "TrayWindow"

// showRunning: the program runs already, so its page is what the user wants.
func showRunning(show uintptr) error {
	h, _, _ := procFindWindowW.Call(uintptr(unsafe.Pointer(utf16Ptr(windowClass))), 0)
	if h == 0 || show == 0 {
		return userError(nil, "TunnelSwitch is already running", "The icon is at the bottom right of the taskbar, maybe behind the small arrow ^.")
	}
	// This start has the right to come to the front; hand it on, so the
	// browser does not open behind everything else.
	var pid uint32
	procGetWindowThreadProcessId.Call(h, uintptr(unsafe.Pointer(&pid)))
	procAllowSetForegroundWindow.Call(uintptr(pid))
	procPostMessageW.Call(h, show, 0, 0)
	return nil
}

// smokeCheck shows every state once, so the CI proves Windows takes the icons.
func (t *tray) smokeCheck() {
	for _, state := range []string{stateOn, stateWaiting, stateError, stateOff} {
		h := makeIcon(state)
		if h == 0 {
			t.logger.Error("icon not made", "state", state)
			return
		}
		procDestroyIcon.Call(h)
	}
	sealed, err := seal([]byte("smoke"))
	if err == nil {
		var plain []byte
		if plain, err = unseal(sealed); err == nil && string(plain) != "smoke" {
			err = errors.New("something else came back")
		}
	}
	if err != nil {
		t.logger.Error("sealing", "err", err)
		return
	}
	if err := copyText(t.hwnd, smokeText); err != nil { // the CI reads it
		t.logger.Error("clipboard", "err", err)
		return
	}
	t.logger.Info("smoke checks ok", "browsers", len(findBrowsers()))
}

func (t *tray) createWindow() error {
	className := utf16Ptr(windowClass)
	hinst, _, _ := procGetModuleHandleW.Call(0)
	wc := wndClassEx{
		lpfnWndProc:   syscall.NewCallback(wndProc),
		hInstance:     hinst,
		lpszClassName: className,
	}
	wc.cbSize = uint32(unsafe.Sizeof(wc))
	if r, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
		return fmt.Errorf("RegisterClassEx: %w", err)
	}
	// A normal window that is never shown, not a message-only window: only
	// normal windows get "TaskbarCreated" after a restart of Explorer.
	title := utf16Ptr(appName)
	h, _, err := procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(title)),
		0, 0, 0, 0, 0, 0, 0, hinst, 0)
	if h == 0 {
		return fmt.Errorf("CreateWindowEx: %w", err)
	}
	t.hwnd = h
	tc := utf16Ptr("TaskbarCreated")
	t.taskbarCreated, _, _ = procRegisterWindowMessageW.Call(uintptr(unsafe.Pointer(tc)))
	return nil
}

func wndProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	t := theTray
	if t == nil || hwnd != t.hwnd {
		r, _, _ := procDefWindowProcW.Call(hwnd, msg, wParam, lParam)
		return r
	}
	switch {
	case msg == trayCallback:
		switch lParam & 0xFFFF {
		case wmLButtonUp, ninBalloonUserClick:
			t.openPage()
		case wmRButtonUp, wmContextMenu:
			t.showMenu()
		}
		return 0
	case msg == wmRefresh:
		t.refresh()
		return 0
	case t.showMessage != 0 && msg == t.showMessage:
		t.openPage()
		return 0
	case msg == wmTimer && wParam == timerWatch:
		t.addIcon()
		return 0
	case msg == wmTimer && wParam == timerSmoke:
		t.logger.Info("smoke test finished")
		procDestroyWindow.Call(t.hwnd)
		return 0
	case msg == wmClose:
		procDestroyWindow.Call(t.hwnd)
		return 0
	case msg == wmDestroy:
		procPostQuitMessage.Call(0)
		return 0
	case t.taskbarCreated != 0 && msg == t.taskbarCreated:
		// Explorer was restarted, all icons are gone.
		t.logger.Info("taskbar recreated")
		t.iconMu.Lock()
		t.iconAdded = false
		t.iconMu.Unlock()
		t.addIcon()
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, msg, wParam, lParam)
	return r
}

// ---- icon and notifications ------------------------------------------------

// makeIcon draws the icon in the size of the taskbar. 0 when Windows does
// not take it.
func makeIcon(state string) uintptr {
	size, _, _ := procGetSystemMetrics.Call(smCxSmIcon)
	if size == 0 {
		size = 16
	}
	data, err := iconPNG(int(size), state)
	if err != nil {
		return 0
	}
	const iconVersion = 0x00030000
	h, _, _ := procCreateIconFromResourceEx.Call(uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)), 1, iconVersion, size, size, 0)
	return h
}

func (t *tray) iconData() notifyIconData {
	var nid notifyIconData
	nid.cbSize = uint32(unsafe.Sizeof(nid))
	nid.hWnd = t.hwnd
	nid.uID = trayIconID
	return nid
}

// addIcon puts the icon into the notification area. If that fails (at
// autostart Explorer is sometimes not ready yet), watch tries again every
// two seconds.
func (t *tray) addIcon() {
	tip := t.tooltip()
	t.iconMu.Lock()
	defer t.iconMu.Unlock()
	if t.iconAdded {
		return
	}
	nid := t.iconData()
	nid.uFlags = nifMessage | nifIcon | nifTip
	nid.uCallbackMessage = trayCallback
	nid.hIcon = t.icon
	copyUTF16(nid.szTip[:], tip)
	if r, _, _ := procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&nid))); r == 0 {
		t.logger.Debug("tray icon not added yet")
		return
	}
	t.iconAdded = true
	t.logger.Info("tray icon added")
	if t.pending != nil {
		b := *t.pending
		t.pending = nil
		t.showBalloonLocked(b)
	}
}

// refresh shows the state of the tunnels in the icon and its tooltip.
func (t *tray) refresh() {
	state, tip := t.app.overall(), t.tooltip()
	t.iconMu.Lock()
	defer t.iconMu.Unlock()
	nid := t.iconData()
	nid.uFlags = nifTip
	copyUTF16(nid.szTip[:], tip)
	old := uintptr(0)
	if state != t.shown {
		if h := makeIcon(state); h != 0 {
			old, t.icon, t.shown = t.icon, h, state
			nid.uFlags |= nifIcon
			nid.hIcon = h
		}
	}
	if t.iconAdded {
		procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&nid)))
	}
	if old != 0 {
		procDestroyIcon.Call(old)
	}
}

// tooltip shows on hover. Windows cuts at 127 characters, copyUTF16 too.
func (t *tray) tooltip() string { return t.app.summary() }

// notify shows a notification at the icon (a toast on Windows 10 and 11).
// Safe from any goroutine.
func (t *tray) notify(title, text string, warning bool) {
	t.iconMu.Lock()
	defer t.iconMu.Unlock()
	b := balloon{title: title, text: text, warning: warning}
	if !t.iconAdded {
		t.pending = &b
		return
	}
	t.showBalloonLocked(b)
}

func (t *tray) showBalloonLocked(b balloon) {
	nid := t.iconData()
	nid.uFlags = nifInfo
	nid.dwInfoFlags = niifInfo
	if b.warning {
		nid.dwInfoFlags = niifWarning
	}
	copyUTF16(nid.szInfoTitle[:], b.title)
	copyUTF16(nid.szInfo[:], shorten(b.text, balloonMax))
	procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&nid)))
}

// ---- menu --------------------------------------------------------------------

func (t *tray) showMenu() {
	tr := t.app.tr()
	servers := t.app.store.get().Servers
	menu, _, _ := procCreatePopupMenu.Call()
	if menu == 0 {
		return
	}
	defer procDestroyMenu.Call(menu)

	add := func(flags, id uintptr, text string) {
		p := utf16Ptr(text)
		procAppendMenuW.Call(menu, flags, id, uintptr(unsafe.Pointer(p)))
	}
	add(mfString|mfGrayed, 0, appName+" "+version)
	add(mfSeparator, 0, "")
	add(mfString, menuOpen, tr.T("Open TunnelSwitch"))
	add(mfSeparator, 0, "")
	for i, s := range servers {
		flags := uintptr(mfString)
		if active(t.app.tunnel(s.ID).view().State) {
			flags |= mfChecked
		}
		// & marks a key in a menu; two of them are one to read.
		add(flags, menuServer+uintptr(i), strings.ReplaceAll(s.Name, "&", "&&"))
	}
	if len(servers) > 0 {
		add(mfSeparator, 0, "")
	}
	for i, s := range servers {
		what := proxyAddress(s)
		if len(servers) > 1 {
			what += " (" + strings.ReplaceAll(s.Name, "&", "&&") + ")"
		}
		add(mfString, menuCopy+uintptr(i), sprintf(tr.T("Copy the address for the browser: %s"), what))
	}
	add(mfString, menuCopyPage, tr.T("Copy the address of the page with the switches"))
	add(mfSeparator, 0, "")
	add(mfString, menuOpenLog, tr.T("Open log"))
	auto := uintptr(mfString)
	if autostartEnabled() {
		auto |= mfChecked
	}
	add(auto, menuAutostart, tr.T("Start with Windows"))
	add(mfSeparator, 0, "")
	add(mfString, menuQuit, tr.T("Quit"))

	procSetMenuDefaultItem.Call(menu, menuOpen, 0) // bold: the same as a left click
	var pt point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	// Without SetForegroundWindow the menu does not close when clicking
	// next to it; the WM_NULL after it is the documented second half.
	procSetForegroundWindow.Call(t.hwnd)
	cmd, _, _ := procTrackPopupMenu.Call(menu, tpmRightButton|tpmReturnCmd|tpmBottomAlign,
		uintptr(pt.x), uintptr(pt.y), 0, t.hwnd, 0)
	procPostMessageW.Call(t.hwnd, wmNull, 0, 0)
	t.menuCommand(int(cmd), servers)
}

func (t *tray) menuCommand(cmd int, servers []server) {
	if i := cmd - menuServer; i >= 0 && i < len(servers) {
		go t.toggle(servers[i].ID) // disconnecting may take a moment
		return
	}
	tr := t.app.tr()
	if i := cmd - menuCopy; i >= 0 && i < len(servers) {
		address := proxyAddress(servers[i])
		t.copy(address, sprintf(tr.T("%s belongs into the proxy settings of your browser, not into its address bar."), address))
		return
	}
	switch cmd {
	case menuOpen:
		t.openPage()
	case menuCopyPage:
		t.copyPage()
	case menuOpenLog:
		t.open(t.app.paths.LogFile)
	case menuAutostart:
		on := !autostartEnabled()
		if err := setAutostart(on); err != nil {
			t.logger.Error("autostart", "on", on, "err", err)
			t.notify(appName, t.app.tr().T("Start with Windows could not be changed"), true)
			return
		}
		t.logger.Info("autostart", "on", on)
	case menuQuit:
		t.logger.Info("quit by user")
		procDestroyWindow.Call(t.hwnd)
	}
}

// openPage shows the page in the chosen browser. Whoever opens it by hand
// gets the address instead. Only on the thread of the window (clipboard).
func (t *tray) openPage() {
	if !t.page.show() {
		t.copyPage()
	}
}

func (t *tray) copyPage() {
	t.copy(t.page.copyAddress(), t.app.tr().T("Paste it into the address bar of the browser you like and make a bookmark there."))
}

// firstPage is the page at the start. No browser opens before the user
// said which one.
func (t *tray) firstPage() {
	switch t.app.store.get().PageBrowser {
	case pageOwn:
		return
	case "":
		tr, choice := t.app.tr(), pageOwn
		if askYesNo(sprintf(tr.T("TunnelSwitch is running. Its switches are on a page in the browser: %s"), t.page.address()) + "\n\n" +
			tr.T("Open it in the standard browser of Windows?") + "\n\n" +
			tr.T("If you choose No, the address is copied. Paste it into the browser you like and make a bookmark there. You can change this in the settings at any time.")) {
			choice = pageStandard
		}
		if err := t.app.store.change(func(s *settings) error { s.PageBrowser = choice; return nil }); err != nil {
			t.logger.Warn("choice of the browser not saved", "err", err)
		}
	}
	procPostMessageW.Call(t.hwnd, t.showMessage, 0, 0)
}

// ask: a tunnel needs an answer that only the page can take.
func (t *tray) ask() {
	if t.page.isOpen() || t.page.show() {
		return
	}
	tr := t.app.tr()
	t.notify(tr.T("A server needs your answer"), sprintf(tr.T("Open the page of TunnelSwitch: %s"), t.page.address()), true)
}

// copy puts text into the clipboard and says what it is for.
func (t *tray) copy(text, hint string) {
	if err := copyText(t.hwnd, text); err != nil {
		t.logger.Warn("clipboard", "err", err)
		t.notify(appName, t.app.tr().T("Windows did not take the text into the clipboard"), true)
		return
	}
	t.notify(t.app.tr().T("Copied"), hint, false)
}

func (t *tray) toggle(id string) {
	if active(t.app.tunnel(id).view().State) {
		t.app.disconnect(id)
		return
	}
	if err := t.app.connect(id, false); err != nil {
		t.notify(appName, errorText(t.app.tr(), err), true)
	}
}

// open opens a file with the program Windows has set for it; if there is
// none (.log is often not associated), with Notepad.
func (t *tray) open(path string) {
	if _, err := os.Stat(path); err != nil {
		t.notify(t.app.tr().T("Cannot open the file"), path, true)
		return
	}
	verb, file := utf16Ptr("open"), utf16Ptr(filepath.Clean(path))
	r, _, _ := procShellExecuteW.Call(t.hwnd, uintptr(unsafe.Pointer(verb)), uintptr(unsafe.Pointer(file)), 0, 0, swShowNormal)
	if r > 32 { // ShellExecute: values above 32 mean success
		return
	}
	notepad, arg := utf16Ptr("notepad.exe"), utf16Ptr(`"`+path+`"`)
	r, _, _ = procShellExecuteW.Call(t.hwnd, uintptr(unsafe.Pointer(verb)), uintptr(unsafe.Pointer(notepad)), uintptr(unsafe.Pointer(arg)), 0, swShowNormal)
	if r <= 32 {
		t.logger.Warn("open file", "path", path, "code", r)
		t.notify(t.app.tr().T("Cannot open the file"), path, true)
	}
}

func (t *tray) cleanup() {
	t.iconMu.Lock()
	if t.iconAdded {
		nid := t.iconData()
		procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&nid)))
		t.iconAdded = false
	}
	t.iconMu.Unlock()
}
