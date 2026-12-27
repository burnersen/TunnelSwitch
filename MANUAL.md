# TunnelSwitch: manual

**[← Back to the overview](README.md)** · [Deutsch](ANLEITUNG.md)

## What it is good for

- **Sign in to web sites with the address of your server.** Some sites tie a login or a link to the internet address. Sign in through the tunnel, and what runs on the server can go on with it.
- **Remote Desktop without an open port** on the internet.
- **Pages that only exist on the server** or in its network: a router, a database, an admin page that listens on `127.0.0.1`.
- **A foreign WLAN:** in the hotel the browser talks to your server only, encrypted.
- **Other programs:** everything with a proxy setting, for example `yt-dlp --proxy socks5h://127.0.0.1:1080 ...`.

Good to know: downloads through the tunnel go to the server first and then over your own line, so they are never faster than your line at home. And some sites, streaming services above all, refuse addresses of data centers.

## Adding a server

1. **Add server**, then its name or IP address. If SSH is not on port 22, add the port: `server.example.com:2222`.
2. TunnelSwitch shows the **fingerprint** of the server. Compare it once; the page shows the command that prints it on the server. If another server answers later, TunnelSwitch does not connect and tells you.
3. Choose how to sign in:

| Way | What happens | When |
|---|---|---|
| **Own tunnel user** (recommended) | You sign in once as root or with sudo. TunnelSwitch makes the user `tunnelswitch` on the server, which has no password and no shell and may only tunnel. From then on a key is used that only your Windows account can read. Your login is not saved. | nearly always |
| **An existing login**, root too | Nothing changes on the server. Password (saved only if you tick it) or a key file. | the server is not yours to change, or you want the Terminal as that user |
| **Set it up yourself** | The same as the first way, but you paste the commands into a terminal on the server and type no password here. | you want to see what is done |

The tunnel user only works from here: `/var/lib/tunnelswitch` belongs to root, its key carries `restrict,port-forwarding`. When the new user does not work, for example because the server lets only certain users in, it is removed again and you are told which line in `sshd_config` is in the way.

**What a tunnel can reach:** everything the server itself can reach, including services that listen on its `127.0.0.1` only. That is what makes Remote Desktop through the tunnel work, and the reason to keep the login safe.

## Using it

- **The switch** connects and disconnects. The same servers are in the menu of the icon (right click). The dot at the icon says how things are: green connected, orange connecting, red something needs you.
- **Open browser through the tunnel** opens a window with a profile of its own, one per server and browser. Its logins and cookies stay there and your normal browser stays as it is. Browser add-ons have to be installed there once.
- **Address for the browser:** type it into any browser or program yourself, **Enter the address** shows how. The port stays the same, so once is enough. When the tunnel is off, the address answers with a page that says so; nothing goes out by the direct way.
- **Your normal Firefox with one click:** get `TunnelSwitch-firefox.xpi` from the [newest version](https://github.com/burnersen/TunnelSwitch/releases/latest), drag the file into a Firefox window and confirm. Allow private windows there, or Firefox does not let it change the setting. A click on the icon sends Firefox through the server (green dot), the next one takes it back. Firefox itself stays on "No proxy", and other proxy extensions have to be off. If your server has another address than `127.0.0.1:1080`: right click the icon > Manage Extension > Preferences.
- **The menu of the icon** (right click) does the daily work without the page: switch a server on or off, copy the address for the browser, copy the address of the page with the switches.
- **The page with the switches in the browser you like:** at the first start TunnelSwitch asks whether it may use the standard browser. If you say No, the address is copied: paste it into your browser and make a bookmark, `http://127.0.0.1:8791/`. The bookmark stays valid, also after a restart and an update. It works in every browser on this PC. The page is there while TunnelSwitch runs.
- **Web pages now see** shows the address of the server as the internet sees it.
- **Add service:** Remote Desktop, a web page or any other port of the server on this computer. `127.0.0.1:3389` as the target is the Remote Desktop of the server itself; `192.168.1.20:80` would be another device in its network.
- **Terminal** opens a console window with SSH on the server, with the login you signed in with. It asks for the password itself.
- **Remove** deletes the server from the list, with its saved login and the browser windows' profiles, and on request the tunnel user on the server.

If the connection breaks, TunnelSwitch tries again after 1, 2, 5, 10 and 30 seconds and then every minute, until you switch it off. A wrong password is never tried twice, so the server does not lock you out.

## Settings

| Setting | Standard | Meaning |
|---|---|---|
| Language | like Windows | German or English |
| Start with Windows | off | starts for your account, without admin rights, and does not open the page |
| Browser for this page | asked at the first start | the standard browser, one of those installed, or none: then you open the page with your bookmark, and a click on the icon copies its address |
| Open this page when TunnelSwitch starts | on | off: TunnelSwitch starts quietly, only its icon appears |
| Show a message when a tunnel connects or is lost | on | the notifications of the icon |
| Show which address web pages see | on | asks checkip.amazonaws.com, or api.ipify.org, through the tunnel |
| Look for a new version once a day | on | asks GitHub for the number of the newest version, nothing else is sent |
| Install new versions by itself | off | only while no tunnel is on and its page is closed; otherwise you get the notice |

Per server under **Edit**: name, SSH port, port of the address for the browser, services, and whether it connects when TunnelSwitch starts.

## Command line

| Flag | What it does |
|---|---|
| `-version` | Prints the version |
| `-check` | Checks the list of servers and settings, changes nothing |
| `-debug` | Writes more details to the log |

Exit codes: `0` everything fine, `1` something failed (the message says what to do), `2` wrong call.

## Where its files are

| What | Where |
|---|---|
| Servers and settings | `%APPDATA%\TunnelSwitch\TunnelSwitch.json` |
| Browser profiles of the tunnels | `%LOCALAPPDATA%\TunnelSwitch\browser` |
| Log | `%LOCALAPPDATA%\TunnelSwitch\logs\tunnelswitch.log`, at most 2 MB, three older parts are kept |
| Start with Windows | `HKEY_CURRENT_USER\Software\Microsoft\Windows\CurrentVersion\Run`, value `TunnelSwitch` |

**Portable:** an empty file `portable.txt` next to the exe keeps everything in that folder. Saved logins still open on the same Windows account only.

**Update:** when a new version is out, the page says so: **Update now** loads it, compares its checksum with the list of the release, tries whether it starts, puts it in place and starts it. Tunnels that are on stop for a few seconds and come back. The version before stays next to it as `TunnelSwitch.exe.bak`, and **Bring back the version before** in the settings returns to it (and switches off installing by itself). By hand: quit TunnelSwitch (right click the icon), replace the exe, start it again. The Firefox extension stays as it is.

**Uninstall:** remove the servers in the list (with the tunnel user), switch off *Start with Windows*, quit, delete the exe and the folders above.

## How it is protected

- The server's key is checked before any password is sent.
- Saved passwords and keys are sealed by Windows (DPAPI) for your account. The page never gets them back.
- The address for the browser and the services listen on `127.0.0.1` only: other devices cannot use them. Every program on your PC can, that is how proxies without a password work.
- The page of TunnelSwitch opens for your Windows account only: TunnelSwitch asks Windows whose program is calling. Other accounts on the PC, other devices and other web pages are refused.
- No telemetry, no account. Once a day it asks GitHub for the number of the newest version; you can switch that off.

## Passwords and keys: what you have to keep

Only the login of your server (root, or a user with sudo), best in a password manager. Everything else TunnelSwitch can make anew:

- **The tunnel user has no password.** TunnelSwitch makes a key, saves it encrypted and uses it by itself. You never see it.
- **The exe deleted or replaced:** nothing is lost, the files are in the folders above.
- **The files are gone, a new PC, Windows installed anew:** add the server again and sign in once as root or with sudo. It gets a new key.
- **Old access keys on the server:** TunnelSwitch recognises the ones it made. The lost one of the same PC goes by itself. If there are others, it names the computer and the date and asks before it changes anything: delete them, or keep them for a second PC. Keys you put in by hand are never touched.
- **Several PCs** may use the tunnel, each with a key of its own, also at the same time. **Sign out other computers** at a server leaves only the PC you are at.
- *Remove* with the tick for the tunnel user takes the key of this PC away, and the user too when no other key is left.

## When something does not work

| What you see | What helps |
|---|---|
| **User or password is wrong** for root | Many servers let root in with a key only. Use a key file, or another user who may use sudo. |
| **Cannot reach** the server | Address and port right? Does the firewall of the server (or of your provider) let SSH in? If it worked before, the server may have locked you out for a while (fail2ban). |
| **The server only lets certain users in** | Add `tunnelswitch` to the line it names in `/etc/ssh/sshd_config`, restart SSH, try again. |
| **The server allows no tunnels** | `AllowTcpForwarding yes` in `/etc/ssh/sshd_config`. |
| **The server shows another fingerprint** | Normal after it was set up anew. Otherwise do not go on. |
| **This is a key of PuTTY** | Open it in PuTTYgen, *Conversions > Export OpenSSH key*. |
| A site still says no | It refuses addresses of data centers. TunnelSwitch cannot change that. |

The log says more; **Open log** is in the menu of the icon.

## Building it yourself

You need Go (the version in [`go.mod`](go.mod)).

```
go test ./...
GOOS=windows go build -ldflags "-H windowsgui" -o TunnelSwitch.exe .
```

A local build calls itself version `dev`; releases get their version from the tag. Under Linux the program runs too, without icon: it prints the address of its page. That is meant for tests.
