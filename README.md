<h1 align="center">Vaulty</h1>

<p align="center">
  <strong>An offline, open source password manager for Windows and Linux.</strong><br>
  One encrypted KeePass file on your own disk. No account, no cloud, no telemetry.
</p>

<p align="center">
  <a href="https://github.com/jolovicdev/vaulty/actions/workflows/ci.yml"><img src="https://github.com/jolovicdev/vaulty/actions/workflows/ci.yml/badge.svg" alt="CI"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/licence-MIT-blue.svg" alt="MIT licence"></a>
  <img src="https://img.shields.io/badge/platform-Windows%20%7C%20Linux-lightgrey.svg" alt="Windows and Linux">
  <img src="https://img.shields.io/badge/format-KDBX%203.1%20%7C%204-brightgreen.svg" alt="KDBX 3.1 and 4">
</p>

<p align="center">
  <img src="docs/main-dark.png" alt="The Vaulty password manager: groups and tags, the entry list, and an entry with its password and one-time code">
</p>

Vaulty keeps your passwords in a single encrypted KDBX file, the format
KeePass and KeePassXC use, so the vault is never tied to this program.
KeePassXC opens anything Vaulty writes, and Vaulty opens the KDBX 3.1 and
KDBX 4 vaults KeePassXC made. There is no account to create and no server
behind it. To use a vault on two machines, keep the file in Syncthing or any
other sync folder: Vaulty notices when another machine changed it and offers
to merge.

It is a small desktop app written in Go with [Wails](https://wails.io), and
it is built around the keyboard. `Ctrl K` opens a command palette, you type a
few letters, and `Enter` copies the password.

## Features

- Opens and saves KeePass vaults (KDBX 3.1 and 4) with a master password, a
  key file, or both, and rotates master credentials with fresh salts and IVs
- Command palette and fuzzy search across titles, usernames, URLs and tags
- One-time codes (TOTP) with a countdown, offline QR code display, and QR
  import from an image file or pasted screenshot
- Password and passphrase generator backed by `crypto/rand` and the EFF word
  list
- Offline vault health audit for weak, reused, expired and soon-expiring
  entries
- Imports the unencrypted exports of Proton Pass, Bitwarden and 1Password
- Group management (create, rename, move, delete), custom fields with copy and
  additional URL open actions, tags, notes, entry expiry dates, duplication,
  entry history with restore, and a recycle bin KeePassXC recognises as its own
- Saves every change by itself, atomically, keeps five rolling backups beside
  the vault, checks for external disk changes on focus, and previews merges
  before applying them
- Clears a copied password from the clipboard after 15 seconds and keeps it
  out of Windows Clipboard History
- Locks itself after five minutes idle, and as soon as the USB drive
  holding its key file is pulled out
- Light and dark themes that follow the OS
- A single portable `.exe` on Windows, no installer

The strength meter grades a password you chose and only describes one you
were issued. Paste a GitHub token and it reads `GitHub personal access token
· 197 bits` instead of showing a green bar, because there is nothing you
could do with a grade. It knows 23 token formats.

## Screenshots

| ![Command palette searching a KeePass vault](docs/palette-dark.png) | ![Unlock screen with recent vaults](docs/unlock-dark.png) |
|---|---|
| The command palette on `Ctrl K` | The unlock screen |
| ![Entry editor with a pasted API token](docs/editor-dark.png) | ![Password generator](docs/generator-dark.png) |
| A pasted token, described rather than graded | The generator on `Ctrl G` |

![Vaulty in the light theme](docs/main-light.png)

## Keyboard shortcuts

| Keys | Action | Keys | Action |
|---|---|---|---|
| `Ctrl K` | Command palette | `Ctrl N` | New entry |
| `Ctrl F` | Search | `Ctrl E` | Edit entry |
| `Ctrl C` | Copy password | `Ctrl H` | Entry history |
| `Ctrl B` | Copy username | `Ctrl G` | Password generator |
| `Ctrl T` | Copy one-time code | `Ctrl O` | Open another vault |
| `Ctrl U` | Open URL | `Ctrl L` | Lock |
| `Ctrl R` | Reveal password | `Ctrl ,` | Settings |

Every action is also in the right-click menus and the footer, and
`Ctrl Shift /` lists all the bindings.

## Install

Download the [latest release](https://github.com/jolovicdev/vaulty/releases/latest).
Each one is built from its tag by
[a workflow in this repository](.github/workflows/release.yml), and
`SHA256SUMS` sits beside the binaries:

```sh
sha256sum -c SHA256SUMS --ignore-missing
```

**Windows.** `vaulty-windows-amd64.exe` is portable. There is no installer,
settings live in `%APPDATA%\vaulty\settings.json`, and nothing else is written
outside the vault's own folder. It needs the WebView2 runtime, which Windows 11
already has; if it is missing, Vaulty says so instead of downloading it. The
executable is not code signed, so SmartScreen asks once: More info, then Run
anyway.

**Linux.** `vaulty-linux-amd64` needs WebKitGTK 4.1 (`libwebkit2gtk-4.1-0` on
Debian and Ubuntu) and, for copying, `wl-copy` on Wayland or `xclip`/`xsel` on
X11.

```sh
chmod +x vaulty-linux-amd64 && ./vaulty-linux-amd64
```

### Build from source

```sh
sudo apt install libgtk-3-dev libwebkit2gtk-4.1-dev   # Linux only
make deps      # npm ci in frontend/
make build     # build/bin/vaulty
make check     # tests and linters
```

The `webkit2_41` build tag selects WebKitGTK 4.1; drop it on a distribution
that only ships 4.0. `make build-windows` cross-compiles the portable
`build/bin/vaulty.exe` with its icon. It uses the Wails CLI, which
`make tools` installs, and `make build-windows-bare` is the fallback without
it.

## Importing

Import from Proton Pass, Bitwarden or 1Password is in the command palette and
the footer's action menu. It reads these unencrypted exports:

| From | Files |
|---|---|
| Proton Pass | `.zip`, `.json`, `.csv` |
| Bitwarden | `.json`, `.csv` |
| 1Password | `.1pux`, `.csv` |

The dialog says what the file holds before anything is written. The entries
go into a new group, such as `Imported from Proton Pass`, with a subgroup for
each vault or folder they had there. Cards, identities, notes and SSH keys
become entries whose values are custom fields, and card numbers, codes and
key material are stored protected. Extra URLs are stored as `KP2A_URL_1` and
up, which KeePassXC reads as further URLs of the same entry. Items in the
trash, passkeys and attached files are left out, and the dialog counts them.
An encrypted export is refused; export again without a password. The export
file holds every password in the clear, so delete it once the import checks
out.

## KeePassXC compatibility

The test suite drives the real `keepassxc-cli` to check that KeePassXC reads
what Vaulty writes: all four fixture formats, protected custom fields, matching
TOTP codes and the shared recycle bin. The other direction is covered by a
vault that KeePassXC created, committed as a fixture.

```sh
make test-interop
VAULTY_KEEPASSXC=/usr/bin/keepassxc-cli make test-interop   # explicit path
```

One check stays manual, because `keepassxc-cli` only writes KDBX 3.1: create a
KDBX 4 database in the KeePassXC GUI with a protected custom field and a TOTP
secret, open and edit it in Vaulty, then open it in KeePassXC again.

A KDBX 4 vault whose key derivation is set to Argon2id does not open yet.
gokeepasslib derives keys with Argon2d or AES-KDF only, so Vaulty detects the
Argon2id KDF header and asks you to switch to Argon2d in KeePassXC under
Database Settings, Encryption.

## Security

The vault is a standard KDBX file. A vault created here derives its key with
Argon2d at 64 MiB and ten passes and is encrypted with ChaCha20, with an HMAC
over the header; one made elsewhere keeps the settings it came with. Vaulty
implements no cryptography of its own: the format handling is
[gokeepasslib](https://github.com/tobischo/gokeepasslib) and the primitives
are the Go standard library.

Vaulty makes no network requests. There is no telemetry and no update check,
the interface runs under a Content Security Policy that allows no remote
origin, and the fonts and assets are compiled into the binary. The entry list
the interface holds never contains a password, a note or a protected field.
Revealing one fetches that single field, and copying a stored secret happens
on the Go side, so it never passes through the webview.

Saves are atomic: the vault is written to a temporary file, flushed, then
renamed over the original, so a crash cannot leave half a vault. Five backups
are kept beside it, each the file as a session found it before its first save.
If something else changed the file, a sync client or KeePassXC, Vaulty refuses
to overwrite it and offers to reload, save a copy or merge. Locking drops the
open database and its keys.

### A key file on a USB drive

A vault can need a key file as well as the master password. Put the key
file on a USB drive and keep the vault on your disk, and the vault opens only
with the drive plugged in and the password typed: something you have and
something you know. Losing the drive alone, or the password alone, gives
nobody the vault.

While such a vault is open, Vaulty checks once a second that the key file is
still there, and locks the moment it is not. Pull the drive and the vault
locks the same way it does after an idle timeout. With the vault locked, the
unlock screen waits for the drive and moves the cursor to the password when
you plug it back in. Settings has a switch to turn the lock off.

Two things to know:

- The lock is the app choosing to lock. The key is derived once, at unlock,
  so removing the drive does not make an open vault unreadable; it makes
  Vaulty drop it, as the idle lock does.
- Without the key file the vault cannot be opened at all, by Vaulty, by
  KeePassXC or by anyone else. Keep a second copy somewhere safe, away from
  the drive, because USB drives die.

On Linux, test it with your own drive once: a drive pulled out without being
ejected is noticed when the system unmounts it, which udisks normally does
straight away.

To report a problem, see [SECURITY.md](SECURITY.md).

## What it doesn't do

Browser integration and autofill, auto-type, attachments, passkeys,
plugins, mobile apps, a sync service, several vaults open at once, or locking
when the OS session locks. KeePassXC has several of these and opens the same
file, so the two work side by side.

## Development

```
main.go                  Wails setup: window, CSP, embedded assets
app.go                   Binding layer; session state behind a mutex
internal/vault           KDBX open, list, reveal, edit, save, merge
internal/clipboard       Per-OS clipboard with a timed clear
internal/generator       crypto/rand passwords and EFF passphrases
internal/totp            otpauth URIs and RFC 6238 codes
internal/qr              Offline QR code encoder and image decoder
internal/importer        Proton Pass, Bitwarden and 1Password exports
internal/settings        JSON preferences in the OS config dir. No secrets
internal/strength        Pattern-based guess estimate
frontend/src/styles      Design tokens, then everything built from them
frontend/src/lib/api.ts  The only module that touches the Wails bridge
```

`internal/vault` has no Wails import and is tested entirely from `go test`,
with fixtures in KDBX 3.1 and 4, with and without a key file. `make check` is
what CI runs, and `make help` lists every target.

## Licence

MIT, see [LICENSE](LICENSE). The bundled fonts, the EFF word list and the
dependencies are listed in [THIRD-PARTY.md](THIRD-PARTY.md).
