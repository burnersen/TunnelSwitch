# Code signing policy

> **Status:** `TunnelSwitch.exe` is not code signed yet. Free code signing
> through the [SignPath Foundation](https://signpath.org) is planned as soon as
> TunnelSwitch is known well enough to qualify. Everything for it is prepared, and
> this policy already describes how it will work. Every release says in its
> text whether its files are signed.
>
> Once signing is active: free code signing provided by
> [SignPath.io](https://about.signpath.io), certificate by
> [SignPath Foundation](https://signpath.org).

## What is signed

Only `TunnelSwitch.exe`, built from the source code in this repository by the
[release workflow](.github/workflows/release.yml) on GitHub-hosted runners.
Nothing that was built elsewhere is signed with this certificate. Every
signing request is approved by hand, release by release.

TunnelSwitch downloads no other programs.

The file properties of the signed exe name the product `TunnelSwitch` and the
version of the release; SignPath refuses to sign a file that does not match.

## Team roles

| Role | Who |
| ---- | --- |
| Committers and reviewers | [burnersen](https://github.com/burnersen) |
| Approvers | [burnersen](https://github.com/burnersen) |

Changes from anybody else (pull requests) are reviewed by a committer before
they are merged. All team members use multi-factor authentication for GitHub
and for SignPath.

## Privacy policy

This program will not transfer any information to other networked systems
unless specifically requested by the user or the person installing or
operating it.

What TunnelSwitch does on the network, and only for that:

- It connects to the servers you add, over SSH, when you switch them on (or at
  the start, if you ticked that).
- While connected it carries what your browser or programs send to the address
  you gave them.
- After connecting it asks checkip.amazonaws.com or api.ipify.org, through the
  tunnel, which address web pages see. One setting switches that off.

There is no telemetry, no update check, no account and no advertising.

## Changes to your files

TunnelSwitch writes only its own settings, log and browser profiles (see the
[manual](MANUAL.md#where-its-files-are)). On a server it changes something only
when you choose the tunnel user: that adds one user and its folder
`/var/lib/tunnelswitch`, and *Remove* takes both away again.

## Verifying a download

- **Checksums:** every release has `SHA256SUMS.txt`. In PowerShell:
  `Get-FileHash TunnelSwitch.exe` and compare.
- **Signature** (once active): right-click `TunnelSwitch.exe` > *Properties* >
  *Digital Signatures*. A signed release shows *SignPath Foundation*.
- **Build it yourself:** see [Building it yourself](MANUAL.md#building-it-yourself).

## Reporting a problem

If you think a signed file of this project does something it should not,
please open an [issue](https://github.com/burnersen/TunnelSwitch/issues).
Signed files that break these rules can also be reported to the
[SignPath Foundation](https://signpath.org).
