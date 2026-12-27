<div align="center">

# TunnelSwitch

**English** · [Deutsch](README.de.md)

### Use the internet with the address of your own server, at the flick of a switch

A small Windows program that opens an SSH tunnel to any server of yours and gives you an address for your browser. One EXE, nothing to install.

[![CI](https://github.com/burnersen/TunnelSwitch/actions/workflows/ci.yml/badge.svg)](https://github.com/burnersen/TunnelSwitch/actions/workflows/ci.yml)
[![Windows x64 | ARM64](https://img.shields.io/badge/Windows-10%2F11%20x64%20%7C%20ARM64-0078D6?logo=windows)](#-requirements)
[![Made with Go](https://img.shields.io/badge/Made%20with-Go-00ADD8?logo=go)](MANUAL.md#building-it-yourself)
[![License: GPLv3](https://img.shields.io/badge/License-GPLv3-blue)](#-license)
[![Ko-fi](https://img.shields.io/badge/Ko--fi-Support%20me-FF5E5B?logo=kofi&logoColor=white)](https://ko-fi.com/burnersen)

**[⬇️ Download](https://github.com/burnersen/TunnelSwitch/releases/latest)** · **[📖 Manual](MANUAL.md)** · **[☕ Buy me a coffee](https://ko-fi.com/burnersen)**

<img src="docs/screenshot-en.png" alt="TunnelSwitch with one connected server: its address for the browser, the address web pages see, and its Remote Desktop" width="760">

</div>

> 💜 **Using TunnelSwitch and happy with it?** A ⭐ on GitHub is the easiest way to let me know.

## ⚡ 30 seconds, no manual

1. Download `TunnelSwitch.exe` and start it. It asks in which browser its page should open, its icon sits at the bottom right of the taskbar.
2. **Add server**: type in its address, compare the fingerprint, sign in once.
3. **Open browser through the tunnel**. Web pages now see the address of your server.

## ✨ What it does

- **Any server you reach with SSH**, several at once, each with a switch of its own.
- **Any browser:** a window with its own logins on a click (Chrome, Edge, Firefox, Brave, Vivaldi and others), or type the address `127.0.0.1:1080` into the browser or program you like. SOCKS5 and HTTP, no password.
- **Your normal Firefox:** a [small extension](extension/src) switches it to the server and back with one click. It can change the proxy setting and nothing else: no access to pages, no data.
- **Everything else stays as it is:** only what uses the address goes through the tunnel.
- **Nothing slips past it:** when the tunnel is off, the address refuses instead of going out directly.
- **Remote Desktop without an open port:** the Remote Desktop, a web page or any other service of the server, on your PC only.
- **A user on the server that may only tunnel,** made for you on the first sign-in. Or use a login you have, root too. Or paste the commands yourself.
- **Comes back by itself** after sleep, a new WLAN or a restart of the server.
- **Updates on a click,** checked before the swap, the version before stays as a backup.
- **German and English.**

## 💻 Requirements

- Windows 10 or 11 (x64 or ARM64), no admin rights.
- A server with SSH, for example a small Linux server. TunnelSwitch brings no server and is no VPN service.

<a id="smartscreen"></a>
**Windows SmartScreen** may warn because the files are not digitally signed yet. Choose "More info", then "Run anyway". Every release is built by GitHub Actions from this repository, and `SHA256SUMS.txt` lists the checksum of every file. More in [CODE_SIGNING.md](CODE_SIGNING.md).

## 📚 More

[Manual](MANUAL.md): every setting, what is stored where, how it is protected, what to do when something does not work, building it yourself.

## 📜 License

GPL-3.0-only, see [LICENSE](LICENSE). Free to use, at home and at work, without any warranty. The Go libraries inside are listed in [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).

## 💬 Feedback

Found a bug or have an idea? [Open an issue](https://github.com/burnersen/TunnelSwitch/issues). Look through the log before you attach it: it holds the addresses of your servers.
