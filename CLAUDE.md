# Instructions for AI in this project

Applies to every AI working here (`AGENTS.md` points here). This file is public: only write what anyone may read. Private notes go to `_notes/` (not committed).

## Basis

- This project follows the **dev-starterkit** (`burnersen/dev-starterkit`, private). Kit version when created: **3.10**, template `go-tray`. Before larger work, fetch the kit, read `00-INDEX.md` and only the guides the task needs (`03` to `09`). If the kit is newer than the version above, say in one sentence what changed according to the newest entries at the top of `CHANGELOG.md`.
- **Language**: everything written into this repo is English (code, comments, commits, README, docs, release notes). The chat with the user is German, casual, without dashes. The language of the program's user interface is in the profile below; for new user-facing text ask the user if it is not decided yet (`09-docs.md`, D1).
- First say how you understood the task, wait for an okay on anything larger.
- When something does not work or is not advisable, do not stop at "not possible": name two or three ways that would work instead and which one you would take (`01-workflow.md`, A14).
- Commands the user runs: one complete block to copy, with a backup first and the command to undo (`01-workflow.md`).

## Profile

| | |
|---|---|
| Purpose | Switch an SSH tunnel to any server on and off; an address for the browser (SOCKS5 and HTTP) sends it out from the server, services of the server (Remote Desktop) come to the PC |
| Visibility | public |
| Language of code, comments, commits, docs | English |
| Language of the user interface | German and English (switchable) |
| Platforms | Windows 10 and 11, x64 and ARM64 (tray icon, the page opens in the browser) |
| License | GPL-3.0-only |

## Commands

```
gofmt -l .                      # must stay empty
go vet ./... && GOOS=windows go vet ./... && GOOS=windows GOARCH=arm64 go vet ./...
go test -race -count=1 ./...    # everything but the Windows calls runs under Linux too
sudo env TUNNELSWITCH_TEST_SSHD=1 go test -run TestRealServer -v .   # real OpenSSH: makes users, changes sshd (CI or container only)
TUNNELSWITCH_TEST_UPDATE=1 go test -run TestRealUpdate -v .          # an old version updates itself to a new one and back
TUNNELSWITCH_TEST_BROWSERS=1 go test -run TestRealBrowsers -v .      # opens the installed browsers through a tunnel
GOOS=windows go build -ldflags "-H windowsgui" -o TunnelSwitch.exe .
TUNNELSWITCH_HOME=/tmp/ts go run .   # under Linux: no icon, prints the address of the page
```

The CI runs all of it, on Windows with Chrome, Edge and Firefox and `-smoketest` (icon, DPAPI, log). Release: write `.github/release-notes/1.2.3.md`, then push the tag `v1.2.3` or start "Release > Run workflow" (`07-build-and-release.md`); a version with a suffix becomes a pre-release.

The security guard of the kit (`.github/workflows/guard.yml`, `.github/guard/guard.sh`) looks every day for a fixable flaw in Go or a module and then publishes a patch version by itself, with the checks of `GUARD_TEST`; on trouble it opens an issue and publishes nothing.

## Structure

See the list in the head comment of `main.go`. What is not obvious:

- `os.Exit` is only in `main()`, errors are shown only in `finish()`, all paths come from `paths.go`. `app.go` is what the program can do; page (`page.go`) and icon (`tray_windows.go`) only call it. Everything that needs Windows has a stand-in (`tray_other.go`, `os_other.go`), so the whole program can be tried under Linux.
- Decided with the user: one address `127.0.0.1:PORT` for SOCKS5 and HTTP without a password (Chrome cannot do passwords with SOCKS5); any browser, any server, nothing built in; the tunnel user is recommended, an existing login (root too) is a choice per server.
- **The address keeps its port and stays open while the program runs.** With the tunnel off it refuses with an explanation; it never goes out directly.
- **No browser opens that the user did not choose** (the user's wish): asked at the first start, `settings.PageBrowser`; with `own` a click on the icon copies the address. The page keeps its port, so a bookmark stays valid.
- **The page opens without a token for the same Windows user** (the user's wish of 27.12.2026: no long link). `webguard.go` refuses other hosts and other web pages (`ownPage`: Sec-Fetch-Site, Origin), then asks the system whose connection it is (`sameuser_windows.go`, `ownUser`). The key (`PageKey`, sealed) and its cookie are the way in when the system does not say it; `copyAddress` adds it only then.
- `updater.go`, `update.go` (0.1.0, the user's wish): found by the redirect of `releases/latest` (no API, no pre-releases), checked by `SHA256SUMS.txt` and a test start, swapped with a `.bak`, started with `-after-update=PID -connect=IDS`. **Installing without a click is off at first and only happens with no tunnel on, the page closed and nothing running**, a deliberate exception from S13 by the user's choice. `releaseBase` is a variable for test builds only. A change needs `TestRealUpdate` (`TUNNELSWITCH_TEST_UPDATE=1`, takes port 8791).
- **No password before the server's key was checked, no second try after a refused sign-in** (`errAuth`): fail2ban would lock the user out. Typed passwords stay in memory until disconnect; saved ones are sealed (`secret_windows.go`) and never go to the page.
- `setup.go`: the scripts run as root on somebody's server. They may run again, touch only the user `tunnelswitch` with the home `/var/lib/tunnelswitch`, and leave the keys of other computers alone; a key with the same `from-PLACE` that is no longer in the list is one whose files were lost, and goes. Others are up to the user (`othersAsk`, the user's wish of 27.12.2026: several PCs, or only this one). If the new key does not work, the setup is undone. A change needs `TestRealServer`.
- `extension/`: the switch for the user's normal Firefox (the wish of 27.12.2026, instead of FoxyProxy: "only the proxy"). **It stays that small**: the rights `proxy` and `storage`, no hosts, no connections of its own. It uses `proxy.settings`, so Firefox wants "Run in Private Windows" allowed; the other way (`proxy.onRequest`) would need access to all pages. It has a version of its own: whoever changes `extension/src` raises it in the manifest, Mozilla signs a version only once (`sign.js`, `release.yml` compares). Test: `FIREFOX=... node extension/firefox_check.mjs`.
- Texts: English source in Go (`userError`, `T`) and in the page, German in `ui/i18n.js` for both. A test finds texts without a German line.
- Patterns of the page's server have no method (`page.go`): `GET /` and `/api/...` conflict in Go's ServeMux and panic at the start.
- The house style in `ui/style.css` is the kit's, own rules stand below it. `docs/screenshot-*.png` show made up servers only.

## Open

- Idea of the user's thread, not decided: phones in the home network share the tunnel (then with a password).

## Before every commit

Go through the checklists of `03` to `09` in the kit, at least: gofmt empty, vet and tests green, no new `_ =` without a comment, no secrets and private paths, README and release notes updated when something changes for users. Then `bash <kit>/tools/check-project.sh .`

## The kit learns along

If something comes up that helps other projects too (a bug that can come back, a good solution, a library with a good or bad result, a build trick, a better rule), add it to the kit right away, without asking, and tell the user afterwards in one sentence what went in. Append only, never reload whole files: `21-kit-learns.md` of the kit.
