<p align="center">
  <img src="assets/icon.svg" width="76" height="76" alt="MailCove" />
</p>

<h1 align="center">MailCove</h1>

<p align="center">
  <strong>Every inbox. One calm cove.</strong><br/>
  Native email, calendar &amp; contacts for macOS, Linux, Windows &amp; Android — with local &amp; cloud AI, S/MIME &amp; OpenPGP, and zero Electron.
</p>

<p align="center">
  <a href="https://diver80.github.io/mailcove/"><img src="https://img.shields.io/badge/Website-English-e68e0d?style=for-the-badge" alt="Website in English" height="34" /></a>
  &nbsp;
  <a href="https://diver80.github.io/mailcove/de/"><img src="https://img.shields.io/badge/Webseite-Deutsch-e68e0d?style=for-the-badge" alt="Webseite auf Deutsch" height="34" /></a>
</p>

<p align="center">
  <a href="https://github.com/diver80/mailcove/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/diver80/mailcove/ci.yml?branch=main&style=flat-square&label=CI" alt="CI" /></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-e68e0d?style=flat-square" alt="MIT License" /></a>
  <img src="https://img.shields.io/badge/platforms-macOS%20%C2%B7%20Linux%20%C2%B7%20Windows%20%C2%B7%20Android-1f222e?style=flat-square" alt="macOS · Linux · Windows · Android" />
  <img src="https://img.shields.io/badge/Go%20%2B%20mygo-GPU%20Native-1f222e?style=flat-square" alt="Go + mygo GPU Native" />
</p>

<p align="center">
  <a href="https://diver80.github.io/mailcove/#tour">🎬 1-Min Tour</a> ·
  <a href="https://github.com/diver80/mailcove/releases/latest">⬇️ Latest Release</a> ·
  <a href="docs/ROADMAP.md">🧭 Roadmap</a> ·
  <a href="docs/MCP.md">🔌 MCP</a> ·
  <a href="docs/LOCAL_AI.md">🤖 Local AI</a> ·
  <a href="docs/ARCHITECTURE.md">📐 Architecture</a>
</p>

<br/>

<p align="center">
  <img src="docs/screenshots/app-main-en.png" alt="MailCove Desktop Workspace" width="900" />
</p>

<table align="center">
  <tr>
    <td align="center" width="230"><b>AI Native</b><br/><sub>Local or cloud AI · Triage · MCP server</sub></td>
    <td align="center" width="230"><b>Zero Middleman</b><br/><sub>Direct IMAP/SMTP/DAV · Local SQLite</sub></td>
    <td align="center" width="230"><b>S/MIME + OpenPGP</b><br/><sub>Native crypto · Never sent to AI</sub></td>
    <td align="center" width="230"><b>4 Platforms</b><br/><sub>macOS · Linux · Windows · Android</sub></td>
  </tr>
</table>

<p align="center">
  <sub>Daily-driven on macOS &amp; Android · Free &amp; MIT open source forever · Testers, feedback &amp; PRs warmly welcome!</sub>
</p>

---

## Features at a Glance

<table>
  <tr>
    <td width="50%" valign="top">
      <b>Calm Focus Inbox &amp; Power Triage</b><br/>
      Diver &amp; Diver Light themes (24 total + live Omarchy sync), Focus (<code>Unread &amp; ★</code>), sender avatars, filter pills, <b>Snooze</b> with auto wake-up, 0-token <b>Waiting-for-Reply</b>, and <b>Subscriptions cleanup</b> with SSRF-guarded RFC 8058 One-Click unsubscribe. <b>Colors per account</b> and a <b>Quiet Inbox</b> for accounts that should not notify.
    </td>
    <td width="50%" valign="top">
      <b>Scheduled AI Triage — You Keep the Keys</b><br/>
      Runs on a cron schedule or via <i>Check now</i> in token-saving batches (local 0-token rules first, local AI preferred). Choose autonomy per action (e.g. <i>Label &amp; mark read ≥ 90%</i> + holiday <i>Autonomous until</i>); archive &amp; trash wait in grouped review or virtual AI folders. Undoable per run.
    </td>
  </tr>
  <tr>
    <td valign="top">
      <b>Consistent Right-Side AI Dock &amp; 1-Click MCP</b><br/>
      Run 100 % locally with <b>MTPLX</b> (<a href="docs/LOCAL_AI.md">Inkling 2 Mini</a>), <b>Ollama</b>, <code>llama.cpp</code>, or <code>llamafile</code> — or connect Claude, Gemini, OpenAI &amp; sandboxed CLIs. Connect <b>Claude Code, Claude Desktop, Cursor &amp; Antigravity</b> locally via <code>mailcove --mcp</code> (<a href="docs/MCP.md">docs</a>, read-only default) — <b>you choose which mail accounts agents see</b>, and Activity lists the mails they read or change.
    </td>
    <td valign="top">
      <b>Real Security &amp; Native Encryption</b><br/>
      Full <b>S/MIME</b> (<code>.p12</code>, strict Email EKU, team cert bulk import) and <b>native OpenPGP</b> (PGP/MIME &amp; Inline, no external <code>gpg</code>). <b>Encrypted/decrypted mail is hard-blocked from all AI &amp; MCP paths.</b> Per-account SHA-256 TLS pinning (incl. <b>Proton Mail Bridge</b>), tracker-pixel counter &amp; DAV SSRF guards. Mails render natively; an <b>opt-in HTML view</b> for complex layouts runs without scripts or direct network access.
    </td>
  </tr>
  <tr>
    <td valign="top">
      <b>Cron-Style Calendar &amp; Unified Contacts</b><br/>
      24h Day/Week/Month/Agenda views, collapsible mini-month sidebar, <b>Live-Meeting toolbar pill</b> with 1-click Join (Teams/Meet/Zoom), inline <code>.ics</code> RSVP with <b>Free/Busy conflict badge</b>, bidirectional Google, Microsoft 365 &amp; CalDAV/CardDAV sync, and duplicate contact merger.
    </td>
    <td valign="top">
      <b>4 Platforms, Thunderbird Import &amp; LAN QR</b><br/>
      Native builds for macOS (Universal), Linux (x64/arm64), Windows (x64/arm64), and signed <b>Android APK</b> (Obtainium) with full phone UI parity. Switch in minutes via read-only <b>1-click Thunderbird import</b> or one-shot AES-256-GCM <b>LAN QR-code transfer</b>.
    </td>
  </tr>
</table>

---

## Feature Tour &amp; Screenshots

<p align="center">
  <a href="https://diver80.github.io/mailcove/#tour">
    <img src="docs/video/poster.png" alt="Watch 1-Minute MailCove Feature Tour" width="760" />
  </a><br/>
  ▶ <a href="https://diver80.github.io/mailcove/#tour"><b>Watch 1-min tour (EN)</b></a> ·
  <a href="https://diver80.github.io/mailcove/de/#tour"><b>Auf Deutsch ansehen</b></a> ·
  <a href="https://diver80.github.io/mailcove/video/mailcove-tour.mp4">Download MP4 (3.7 MB)</a>
</p>

### Walkthroughs

Three short, captioned walkthroughs of the real app with demo data. Click one for the video with
controls, in English or [German](https://diver80.github.io/mailcove/de/#walkthroughs).

**A day with MailCove:** Focus, ⌘K, snooze, rules, calendar and phone.

[![A day with MailCove: walkthrough](docs/walkthroughs/daily-en.gif)](https://diver80.github.io/mailcove/#walkthroughs)

<details>
<summary><b>AI on your terms:</b> summaries, writing help, triage and agents</summary>

[![AI on your terms: walkthrough](docs/walkthroughs/ai-en.gif)](https://diver80.github.io/mailcove/?walk=ai#walkthroughs)

</details>

<details>
<summary><b>Private and safe by default:</b> trackers, fake links, sign-in codes, encryption, backup</summary>

[![Private and safe by default: walkthrough](docs/walkthroughs/privacy-en.gif)](https://diver80.github.io/mailcove/?walk=privacy#walkthroughs)

</details>

### Screenshots

<table>
  <tr>
    <td width="50%">
      <img src="docs/screenshots/app-conversation.png" alt="Focus Inbox & Quick-Reply" />
      <p align="center"><b>Focus Inbox &amp; Quick-Reply.</b> Diver Dark, tracker counter, right-side AI dock.</p>
    </td>
    <td width="50%">
      <img src="docs/screenshots/app-calendar-light.png" alt="Cron Calendar in Diver Light" />
      <p align="center"><b>Cron-Style Calendar.</b> Diver Light, 24h week grid, Live-Meeting pill.</p>
    </td>
  </tr>
  <tr>
    <td width="50%">
      <img src="docs/screenshots/app-compose-ai.png" alt="Compose with right-side AI Assist" />
      <p align="center"><b>Compose &amp; Reply AI.</b> WYSIWYG or Markdown + right-side AI Assist.</p>
    </td>
    <td width="50%">
      <img src="docs/screenshots/app-triage-review.png" alt="Scheduled AI Triage Review" />
      <p align="center"><b>Scheduled AI Triage.</b> Grouped by action, guardrails &amp; 1-click Undo.</p>
    </td>
  </tr>
  <tr>
    <td width="50%" align="center">
      <img src="docs/screenshots/mailcove-phone-mailboxes.png" alt="Android drawer with views and folders" width="150" />
      <img src="docs/screenshots/mailcove-phone-list.png" alt="Android Inbox" width="150" />
      <img src="docs/screenshots/mailcove-phone-mail.png" alt="Android Reader" width="150" />
      <p align="center"><b>Android Parity.</b> Swipes, Snooze, Quick-Reply &amp; LAN QR setup.</p>
    </td>
    <td width="50%">
      <img src="docs/screenshots/app-settings.png" alt="Unified AI & MCP Settings" />
      <p align="center"><b>Clean Settings.</b> One Standard AI, Triage presets &amp; 1-click MCP.</p>
    </td>
  </tr>
  <tr>
    <td width="50%">
      <img src="docs/screenshots/app-reading-pane.png" alt="HTML mail in the native reading pane" />
      <p align="center"><b>Native Reading Pane.</b> HTML mails without a browser engine, remote images blocked.</p>
    </td>
    <td width="50%">
      <img src="docs/screenshots/app-html-view.png" alt="Mail in the optional HTML view" />
      <p align="center"><b>Optional HTML View.</b> The original layout, without scripts or direct network access.</p>
    </td>
  </tr>
  <tr>
    <td width="50%">
      <img src="docs/screenshots/app-inspector.png" alt="Message Inspector" />
      <p align="center"><b>Message Inspector.</b> MIME parts, SPF/DKIM/DMARC &amp; delivery path.</p>
    </td>
    <td width="50%">
      <img src="docs/screenshots/app-settings-keys.png" alt="Keyboard Settings" />
      <p align="center"><b>Your Shortcuts.</b> Gmail, Superhuman &amp; Thunderbird presets, any key per action.</p>
    </td>
  </tr>
  <tr>
    <td width="50%">
      <img src="docs/screenshots/app-settings-mcp.png" alt="MCP access per account" />
      <p align="center"><b>MCP on Your Terms.</b> Read-only by default, limited to the mail accounts you allow.</p>
    </td>
    <td width="50%">
      <img src="docs/screenshots/app-contacts-dark.png" alt="Contacts" />
      <p align="center"><b>Contacts.</b> Local, Google &amp; CardDAV, with duplicate merge.</p>
    </td>
  </tr>
</table>

---

## Install

### macOS (Homebrew)

```bash
brew install --cask diver80/tap/mailcove
```

<details>
<summary><b>Linux &amp; Arch Linux / Omarchy</b></summary>
<br/>

```bash
# Homebrew on Linux
brew install diver80/tap/mailcove

# Arch Linux / Omarchy (PKGBUILD — follows Omarchy theme colors live)
git clone --depth=1 https://github.com/diver80/mailcove.git /tmp/mailcove-aur \
  && cd /tmp/mailcove-aur/packaging/aur/mailcove-bin \
  && makepkg -si
```

Prebuilt `x64` and `arm64` binaries are also attached to every [GitHub Release](https://github.com/diver80/mailcove/releases/latest).

</details>

<details>
<summary><b>Android (Obtainium — signed APK, no Play Store needed)</b></summary>
<br/>

1. Install [Obtainium](https://github.com/ImranR98/Obtainium/releases) and tap **Add App**.
2. Enter `https://github.com/diver80/mailcove` → **Add** → **Install**.
3. Transfer your accounts in 10 seconds: on desktop open **☰ → Settings → Devices &amp; MCP → Device Transfer** (QR code) and scan it on Android (same Wi-Fi).

**Android blocks the installation?** Google's developer verification started in four countries in September 2026 and expands worldwide in 2027. MailCove is not registered there, so certified devices may ask you to allow apps from unverified developers once: Android's *advanced flow* in the developer options, which includes a one-day wait. Installing with `adb install` from a computer needs no wait. See [Google's overview](https://developer.android.com/developer-verification).

*(Coming from an APK older than 0.10.12? Uninstall it once first, as 0.10.12+ uses MailCove's own release signing key. Omalauncher home-screen widget guide: [docs/OMALAUNCHER.md](docs/OMALAUNCHER.md).)*

</details>

<details>
<summary><b>Windows</b></summary>
<br/>

Download the installer `mailcove-setup-…-amd64.exe` (most PCs) or `…-arm64.exe` from [GitHub Releases](https://github.com/diver80/mailcove/releases/latest). It installs for your user account only, without administrator rights.

The installer is not code-signed, so Windows may show a SmartScreen warning: compare the file with `SHA256SUMS.txt` of the release, then choose **More info → Run anyway**. The plain `mailcove-windows-….exe` files run without installing.

</details>

<details>
<summary><b>Local MCP Server (Claude Code, Claude Desktop, Cursor, Antigravity)</b></summary>
<br/>

```bash
# Read-only default (never sends email, never permanently deletes, never decrypts S/MIME/PGP)
claude mcp add mailcove -- mailcove --mcp

# Optional opt-ins: --allow-drafts  or  --allow-writes
```

Or use **1-click client setup** inside **MailCove → Settings (`⌘,`) → Devices &amp; MCP**. Full tool list &amp; security design: **[docs/MCP.md](docs/MCP.md)**.

</details>

<details>
<summary><b>Build from Source (Go 1.27+)</b></summary>
<br/>

```bash
git clone https://github.com/diver80/mailcove.git
cd mailcove
./build.sh              # tests, macOS Universal .app, Linux/Windows/macOS binaries + SHA256SUMS
./install.sh            # installs mailcove to ~/.local/bin & MailCove.app to ~/Applications
./build.sh --packages   # .dmg / .deb / .rpm / PKGBUILD
./build.sh --windows-setup  # Windows installers (requires NSIS: brew install makensis)
./build.sh --android    # Android APK/AAB (requires Android NDK)
```

</details>

<details>
<summary><b>Keyboard Shortcuts</b></summary>
<br/>

| Navigate | | Triage | | Write &amp; AI | |
|---|---|---|---|---|---|
| Next / previous | <kbd>J</kbd> <kbd>K</kbd> | Archive &amp; next | <kbd>E</kbd> | Compose | <kbd>C</kbd> · <kbd>⌘N</kbd> |
| Command Palette | <kbd>⌘K</kbd> | Trash &amp; next | <kbd>D</kbd> · <kbd>⌫</kbd> | Reply / All | <kbd>R</kbd> · <kbd>A</kbd> |
| Search / in this email | <kbd>/</kbd> · <kbd>⌘F</kbd> | Star / Star &amp; next | <kbd>S</kbd> · <kbd>⇧S</kbd> | Forward | <kbd>F</kbd> |
| Jump folder / account | <kbd>G</kbd> · <kbd>⇧G</kbd> | Read / unread | <kbd>U</kbd> | AI summary | <kbd>⇧A</kbd> |
| Focus … Activity | <kbd>⌘1</kbd>–<kbd>⌘7</kbd> | Snooze / mute | <kbd>B</kbd> · <kbd>M</kbd> | AI Assistant | <kbd>⌘J</kbd> |
| Undo send / action | <kbd>⌘Z</kbd> | Apply / skip AI | <kbd>O</kbd> · <kbd>⇧O</kbd> | Shortcuts help | <kbd>H</kbd> |

</details>

---

## Accounts, Privacy &amp; Updates

- **First account:** Open **Settings → Accounts → Email → Add New Email Account** and enter your address — MailCove auto-detects servers (built-in presets incl. **Proton Mail Bridge**, domain `autoconfig`, and Thunderbird ISPDB over HTTPS) and supports per-account SHA-256 TLS pinning for self-signed certs. Details: **[docs/SETUP.md](docs/SETUP.md)**.
- **Zero telemetry:** Optional daily GitHub release check sends no IDs and never auto-installs (turn off in Settings or build with `UPDATE_CHECK=off ./build.sh`). **Settings → General → About MailCove → Report a problem …** generates a privacy-scrubbed diagnostics preview before you paste it into an issue.

---

## Documentation &amp; Contributing

[🧭 Roadmap](docs/ROADMAP.md) · [🗺️ Milestones](docs/HISTORY.md) · [📐 Architecture](docs/ARCHITECTURE.md) · [🔌 MCP Server](docs/MCP.md) · [🤖 Local AI](docs/LOCAL_AI.md) · [🧩 Setup Guide](docs/SETUP.md) · [📱 Omalauncher Widget](docs/OMALAUNCHER.md) · [⚖️ MIT License](LICENSE)

Testers (especially on Linux, Windows, and Android), bug reports, feature discussions, and Pull Requests are warmly welcome!
