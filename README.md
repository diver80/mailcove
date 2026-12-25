<p align="center">
  <img src="assets/icon.svg" width="72" height="72" alt="MailCove" />
</p>

<h1 align="center">MailCove</h1>

<p align="center">
  <strong>Native Email, Calendar &amp; Contacts Suite with Flexible Local &amp; Cloud AI</strong><br/>
  <em>Nativer E-Mail-, Kalender- &amp; Kontakt-Client mit flexibler lokaler &amp; Cloud-KI</em>
</p>

<p align="center">
  <a href="https://github.com/diver80/mailcove/actions/workflows/ci.yml"><img src="https://github.com/diver80/mailcove/actions/workflows/ci.yml/badge.svg?branch=main" alt="CI" /></a>
</p>

<p align="center">
  <a href="https://diver80.github.io/mailcove/?lang=en">🌐 Website (EN)</a> ·
  <a href="https://diver80.github.io/mailcove/?lang=de">🌐 Webseite (DE)</a> ·
  <a href="https://diver80.github.io/mailcove/#tour">🎬 Feature Tour</a> ·
  <a href="https://github.com/diver80/mailcove/releases/latest">⬇️ Latest Release</a> ·
  <a href="docs/MCP.md">🔌 MCP Server</a> ·
  <a href="docs/LOCAL_AI.md">🤖 Local AI Guide</a> ·
  <a href="docs/ARCHITECTURE.md">📐 Architecture</a> ·
  <a href="docs/SETUP.md">🧩 Setup: Mail, Google &amp; Outlook</a> ·
  <a href="docs/HISTORY.md">🗺️ Milestones</a> ·
  <a href="docs/ROADMAP.md">🧭 Roadmap</a> ·
  <a href="LICENSE">⚖️ MIT License</a>
</p>

![MailCove Desktop Workspace](docs/screenshots/app-main.png)

> **Status (EN):** Actively in development and **used daily on macOS**. Prebuilt binaries for macOS, Linux, and Windows and a signed Android APK (install and update it with [Obtainium](#android-obtainium)) are attached to every release. **Testers, feedback, and Pull Requests are very welcome!** Licensed under **MIT**.
>
> **Status (DE):** Aktiv in Entwicklung und **täglich auf macOS im produktiven Einsatz**. Fertige Binaries für macOS, Linux und Windows sowie eine signierte Android-APK (Installation und Updates per [Obtainium](#android-obtainium)) hängen an jedem Release. **Tester, Feedback und Pull-Requests sind herzlich willkommen!** Lizenz: **MIT**.

---

## Highlights (EN)

- **Diver Default Theme & Calm Mail Redesign:** Warm dark **Diver** and crisp **Diver Light** themes (default across 24 built-in themes + live Omarchy theme sync). Cleaner **Focus (`Unread & ★`)** inbox with collapsible **`✦ AI suggestions`** folders, compact labeled icon rail (`✦ AI` popover when folded), sender avatars, filter pills (**All / Unread / ★ / Attachments**), a **tracker-pixel counter pill**, **Snooze** (`Later Today` / `Tomorrow` / `Next Week` with auto wake-up), zero-token **Waiting-for-Reply** reminders, and a **Subscriptions & Newsletter Cleanup** manager with SSRF-guarded RFC 8058 One-Click unsubscribe.
- **Consistent Right-Side AI Dock & Inline Quick-Reply:** Open the AI pane consistently on the **right side** in both the main workspace (summarize, translate, extract events/contacts, copilot chat) and detached Compose/Reply windows (`✨ AI Assist`), plus inline **Quick-Reply** in the reading pane with optional AI reply chips and Undo-Send support. **Encrypted/decrypted S/MIME & OpenPGP mails are strictly blocked from ever being sent to any AI backend.**
- **Flexible AI & 1-Click MCP Client Setup:** Run completely locally via **MTPLX** ([Inkling 2 Mini](docs/LOCAL_AI.md) on Apple Silicon), **Ollama**, `llama.cpp`, or `llamafile` — or connect **Anthropic Claude**, **Google Gemini**, **OpenAI**, and sandboxed CLI agents (`claude-cli`, `agy`, `opencode-cli`) with one **Standard AI** and optional per-purpose overrides, **Personal AI Instructions**, and live model dropdowns under **Settings → AI**. Connect **Claude Code**, **Claude Desktop**, **Cursor**, **Antigravity**, or **T3 Code** via the built-in local stdio MCP server (`mailcove --mcp`, read-only by default) with **1-click client setup** & config copy under **Settings → Devices & MCP** ([docs/MCP.md](docs/MCP.md)). Local filter rules (incl. **header-based AI filter suggestions**) run at **0 tokens**.
- **Unified AI Triage (you stay in control):** One unified AI triage workflow (on schedule or via **Check now**) walks your enabled inboxes and suggests one action per mail — read, star, to-do, archive, snooze, trash, or keep — in token-saving batches. Pick per action what may run automatically (recommended: **“Label & mark as read”** at **90 %** confidence, with **“Autonomous until”** set to your last day off); archive and trash wait for you — in the grouped review dialog or in the collapsible **AI folders under Focus** (one per action, read and decide mail by mail with `o` / `⇧O`). Flagged and encrypted mail, invitations, your own threads and known contacts are never touched automatically, and every run is filterable in Activity and undoable. **Local AI (Ollama, llama.cpp, MTPLX) is preferred** — cloud providers need explicit, lasting consent.
- **Cron-Style Integrated Calendar:** **24h Day / Week / Month / Agenda** views (Week & Day on 24h timelines), collapsible **mini-month + multi-account calendar sidebar** with color visibility toggles, a **Live-Meeting toolbar pill** (`now` / `in Xm`) with 1-click Join for Teams/Meet/Zoom/Webex, inline `.ics` RSVP with **Free/Busy conflict badge** & target calendar picker, and two-way **Google Calendar & CalDAV** sync.
- **Native Performance, Security & Privacy:** Single compiled Go binary + GPU-accelerated [mygo](https://github.com/egoist/mygo) UI — zero Electron/Chromium memory overhead. Instant rowid-indexed SQLite FTS5 full-text search, IMAP IDLE, **Formatted / Text / Source** reader (all RFC 5322 headers), embedded **Web Preview** (Jira/Atlassian work items), full **S/MIME** (`.p12`, strict `ExtKeyUsageEmailProtection`, team bulk cert import, encrypted `.ics` & attachments) & **native OpenPGP** (PGP/MIME & Inline PGP without external `gpg`), **per-account SHA-256 TLS certificate pinning** (incl. built-in **Proton Mail Bridge** preset), DAV same-origin & SSRF guards, strict HTML sanitizer & remote-image blocking, encrypted **LAN QR-code** device transfer (AES-256-GCM), and 1-click read-only **Thunderbird import**.
- **Cross-Platform Parity:** Native builds for **macOS** (Apple Silicon & Intel `.app`), **Linux** (`x64`/`arm64`, Omarchy live sync), **Windows** (`x64`/`arm64`), and **Android** (`mygo` phone layout with swipe actions, filter pills, Snooze, Quick-Reply, Live-Meeting bar, and WorkManager background sync).

---

## Highlights (DE)

- **Diver-Standard-Theme & Ruhiges Mail-Redesign:** Standard-Themes **Diver** (warm-dunkel) und **Diver Light** (unter 24 eingebauten Themes + Omarchy-Live-Sync). Aufgeräumter **Fokus (Ungelesen & ★)** mit einklappbaren **`✦ KI-Vorschlägen`**, beschrifteter Icon-Rail (`✦ KI`-Popover im kompakten Modus), Absender-Avataren, Filter-Pills (**Alle / Ungelesen / ★ / Anhang**), **Tracker-Blocker-Zähler**, **Zurückstellen (Snooze)** mit automatischer Wiedervorlage, **0-Token-Ansicht „Wartet auf Antwort“** und **Abos & Newsletter aufräumen** inkl. geschützter 1-Klick-Abmeldung.
- **Konsistentes KI-Panel rechts & Schnellantwort:** Der KI-Assistent sitzt einheitlich **rechts** — sowohl im Hauptfenster (Zusammenfassen, Übersetzen, Termin-/Kontakterkennung, Copilot-Chat) als auch im eigenen Verfassen-/Antworten-Dialog (**✨ KI-Hilfe**), ergänzt durch eine **Schnellantwort-Leiste** mit optionalen KI-Chips im Lesebereich (inkl. Undo-Send). **Verschlüsselte/entschlüsselte S/MIME- & PGP-Mails werden aus Datenschutzgründen niemals an KI-Anbieter gesendet.**
- **Flexible KI & 1-Klick-MCP-Setup:** Komplett lokal mit **MTPLX** ([Inkling 2 Mini](docs/LOCAL_AI.md) auf Apple Silicon), **Ollama**, `llama.cpp` oder `llamafile` – oder flexibel mit **Anthropic Claude**, **Google Gemini**, **OpenAI** sowie CLI-Agenten (`claude-cli`, `agy`, `opencode-cli`) über eine **Standard-KI** mit optionalen Ausnahmen, **Live-Modell-Dropdowns** und **Persönlichen KI-Hinweisen** unter **Einstellungen → KI**. Verbindet **Claude Code**, **Claude Desktop**, **Cursor**, **Antigravity** oder **T3 Code** lokal über `mailcove --mcp` (standardmäßig Read-Only) – inkl. **1-Klick-Client-Einrichtung** unter **Einstellungen → Geräte & MCP** ([docs/MCP.md](docs/MCP.md)). Lokale Filterregeln laufen mit **0 Tokens**.
- **Einheitliche KI-Triage (du behältst die Kontrolle):** Ein einziger KI-Triage-Workflow (nach Zeitplan oder per **Jetzt prüfen**) geht deine aktivierten Posteingänge gebündelt durch und schlägt pro Mail eine Aktion vor — gelesen, Stern, ToDo, archivieren, zurückstellen, Papierkorb oder behalten. Pro Aktion wählst du, was automatisch laufen darf (empfohlen: **„Kennzeichnen & gelesen markieren“** ab **90 %** Sicherheit und **„Selbstständig bis“** auf den letzten freien Tag); Archivieren und Papierkorb warten auf dich — im Prüfdialog gruppenweise oder in den einklappbaren **KI-Ordnern unter Fokus** (einer pro Aktion, Mail für Mail lesen und mit `o` / `⇧O` entscheiden). Markierte und verschlüsselte Mails, Einladungen, eigene Threads und bekannte Kontakte werden nie automatisch angefasst; jeder Lauf ist in der Aktivität filterbar und rückgängig zu machen. **Lokale KI (Ollama, llama.cpp, MTPLX) wird bevorzugt** — Cloud-Anbieter brauchen eine ausdrückliche, dauerhafte Zustimmung.
- **Kalender im Cron-Stil:** **24h-Tag / Woche / Monat / Agenda**, einklappbare **Seitenleiste mit Mini-Monat & Kalender-Filter** inkl. Farbpunkten, **Live-Meeting-Pill** in der Toolbar (`jetzt` / `in Xm`) mit direktem Beitritts-Button (Teams/Meet/Zoom), sowie **Frei/Belegt-Prüfung** bei `.ics`-Einladungen mit Zielkalender-Auswahl und bidirektionaler **Google- & CalDAV**-Synchronisation.
- **Native Performance, Sicherheit & Datenschutz:** Ein einziges kompiliertes Go-Binary mit GPU-beschleunigter [mygo](https://github.com/egoist/mygo)-Oberfläche ohne Electron-Ballast. Sofortige rowid-indizierte SQLite-FTS5-Suche, IMAP IDLE, **Formatiert / Text / Quelltext**-Ansicht, eingebettete Jira-Vorschau, vollständiges **S/MIME** (strikte EKU-Prüfung) & **natives OpenPGP** (ohne externes `gpg`), **SHA-256-TLS-Zertifikat-Pinning pro Konto** (inkl. **Proton-Mail-Bridge**-Vorlage), DAV-Same-Origin- & SSRF-Schutz, blockierte Remote-Bilder, strikter HTML-Sanitizer, **LAN-QR-Code-Transfer** (AES-256-GCM) und rein lesender **1-Klick-Thunderbird-Import**.
- **Plattformübergreifend konsistent:** Native Builds für **macOS** (Universal `.app`), **Linux** (`x64`/`arm64`, Omarchy), **Windows** (`x64`/`arm64`) und **Android** (Telefon-UI mit voller Feature-Parität: Filter-Pills, Snooze, Schnellantwort, Live-Meeting-Leiste & Hintergrund-Sync).

---

## Feature Tour Video (1 min · 1080p)

[![MailCove Feature Tour](docs/video/poster.png)](https://diver80.github.io/mailcove/#tour)

▶ **[Watch inline on website (EN)](https://diver80.github.io/mailcove/?lang=en#tour)** · **[Im Browser ansehen (DE)](https://diver80.github.io/mailcove/?lang=de#tour)** · **[Download MP4 (3.3 MB)](https://diver80.github.io/mailcove/video/mailcove-tour.mp4)**

---

## Screenshots

| Focus Inbox & Right-Side AI Dock (Diver Dark) | Calendar Week Grid & Sidebar (Diver Light) |
|---|---|
| ![Conversations](docs/screenshots/app-conversation.png) | ![Calendar](docs/screenshots/app-calendar-light.png) |

| Reply & Compose with Right-Side AI Assist | Clean Unified AI & Triage Settings |
|---|---|
| ![Compose AI Dock](docs/screenshots/app-compose-ai.png) | ![Settings](docs/screenshots/app-settings.png) |

| Scheduled AI Triage: Review Grouped by Action |
|---|
| ![AI Triage Review](docs/screenshots/app-triage-review.png) |

---

## Quick Start / Installation

### Homebrew (macOS & Linux)

```bash
# macOS (Universal MailCove.app + mailcove CLI)
brew install --cask diver80/tap/mailcove

# Linux / CLI binary
brew install diver80/tap/mailcove
```

### Arch Linux / Omarchy (PKGBUILD)

```bash
git clone --depth=1 https://github.com/diver80/mailcove.git /tmp/mailcove-aur \
  && cd /tmp/mailcove-aur/packaging/aur/mailcove-bin \
  && makepkg -si
```

*(The Arch `PKGBUILD` and `.SRCINFO` live in [`packaging/aur/mailcove-bin/`](packaging/aur/mailcove-bin). MailCove follows Omarchy themes live via `~/.local/state/omarchy/current/theme/colors.toml`.)*

### Android (Obtainium)

Every release ships a signed APK. [Obtainium](https://github.com/ImranR98/Obtainium) installs it straight from GitHub and keeps it up to date – no Play Store needed:

1. Install Obtainium from its [releases page](https://github.com/ImranR98/Obtainium/releases) (allow installing apps from this source when Android asks).
2. In Obtainium tap **Add App**, enter `https://github.com/diver80/mailcove` and tap **Add**, then **Install**.
3. Set up your accounts: on the desktop open ☰ → Settings → Devices & MCP → **Device Transfer** and create a QR code; on the phone tap **Transfer from computer (QR code)** and photograph it (same Wi-Fi). Tapping the copied `mailcove-pair://` link works too.
4. Updates: Obtainium checks GitHub in the background and offers each new release; pull down in its app list to check right away.

> Since 0.10.12 the APK carries MailCove's own signing key. Coming from an older APK, uninstall it once first (Android refuses updates whose key changed).

**Home-screen widget:** with [Omalauncher](https://github.com/SimonSchubert/omalauncher) a coding agent can build a MailCove widget from your new-mail notifications – prompt and privacy notes in **[docs/OMALAUNCHER.md](docs/OMALAUNCHER.md)**.

**DE:** Jedes Release enthält eine signierte APK. [Obtainium](https://github.com/ImranR98/Obtainium) installiert sie direkt von GitHub und hält sie aktuell – ganz ohne Play Store:

1. Obtainium von der [Release-Seite](https://github.com/ImranR98/Obtainium/releases) installieren (Installation aus dieser Quelle erlauben, wenn Android fragt).
2. In Obtainium **App hinzufügen**, `https://github.com/diver80/mailcove` eintragen, **Hinzufügen** und dann **Installieren** tippen.
3. Konten einrichten: am Desktop unter ☰ → Einstellungen → Geräte & MCP → **Geräte-Übertragung** einen QR-Code erzeugen, am Handy **Vom Computer übernehmen (QR-Code)** tippen und den Code abfotografieren (gleiches WLAN). Ein Tipp auf den kopierten `mailcove-pair://`-Link geht auch.
4. Updates: Obtainium prüft GitHub im Hintergrund und bietet jedes neue Release an; in der App-Liste nach unten ziehen prüft sofort.

> Seit 0.10.12 ist die APK mit MailCoves eigenem Schlüssel signiert. Eine ältere APK vorher einmal deinstallieren (Android lehnt Updates mit geändertem Schlüssel ab).

**Homescreen-Widget:** Mit [Omalauncher](https://github.com/SimonSchubert/omalauncher) baut ein Coding-Agent aus deinen Neue-Mail-Benachrichtigungen ein MailCove-Widget – Prompt und Datenschutz-Hinweise in **[docs/OMALAUNCHER.md](docs/OMALAUNCHER.md)**.

### First mail account

Open **Settings → Accounts → Email → Add New Email Account** and type your email address: MailCove picks the provider's servers automatically (built-in list incl. **Proton Mail Bridge**, then the domain's `autoconfig` file and the Thunderbird provider database, HTTPS only) and tests the sign-in before saving. Self-signed server certificates can be inspected and pinned by SHA-256 fingerprint per account right inside the form. Gmail and iCloud need an app password; GMX and WEB.DE need IMAP enabled in their webmail. Details: **[docs/SETUP.md](docs/SETUP.md)**.

**DE:** Unter **Einstellungen → Konten → E-Mail → Neues E-Mail-Konto hinzufügen** die E-Mail-Adresse eintippen: MailCove erkennt die Server des Anbieters automatisch (eingebaute Liste, dann die `autoconfig`-Datei der Domain und die Thunderbird-Anbieterdatenbank, nur HTTPS) und prüft die Anmeldung vor dem Speichern. Gmail und iCloud brauchen ein App-Passwort, bei GMX und WEB.DE muss IMAP im Webmailer aktiviert sein.

### Local MCP Server (Claude Code, Claude Desktop, Cursor, Antigravity)

```bash
# Claude Code (read-only by default; add --allow-drafts or --allow-writes optionally)
claude mcp add mailcove -- mailcove --mcp
```

Full setup snippets, tool list, and security guarantees: **[docs/MCP.md](docs/MCP.md)** (also available with 1-click copy inside **MailCove → Settings → Devices & MCP**).

### GitHub Releases or Build from Source

Download the latest prebuilt release from [GitHub Releases](https://github.com/diver80/mailcove/releases/latest), or build from source (Go 1.27+):

```bash
git clone https://github.com/diver80/mailcove.git
cd mailcove
./build.sh        # tests, macOS MailCove.app, Linux/Windows/macOS binaries + SHA256SUMS
./install.sh      # installs mailcove to ~/.local/bin and MailCove.app to ~/Applications (set MAILCOVE_APP_DIR=/Applications for /Applications)
```

Additional build targets:

```bash
./build.sh --packages                                                    # .dmg / .deb / .rpm / PKGBUILD / Windows installer
./build.sh --android                                                     # Android APK/AAB (requires Android NDK)
MAILCOVE_RENDER=docs/screenshots go test ./internal/nativeui -run TestRenderScreens
```

### Updates & reporting problems

MailCove checks GitHub for a newer release at most once a day and only shows a hint (*What's new*, *Download*, *Skip this version*) – it never downloads or installs anything and sends no identifiers. Turn it off under **Settings → General → About MailCove → Check for updates**; package builds can remove it with `UPDATE_CHECK=off ./build.sh` (`-ldflags "-X main.updateCheck=off"`). Homebrew and distribution packages are pointed to their package manager instead of a download link. Found a bug? **Report a problem …** in the same place shows a privacy-scrubbed diagnostics text (no passwords, tokens, addresses or mail content), copies it and opens the GitHub bug form for you to paste it.

**DE:** MailCove fragt höchstens einmal am Tag bei GitHub nach einer neueren Version und zeigt nur einen Hinweis (*Was ist neu*, *Download*, *Diese Version überspringen*) – es lädt oder installiert nichts und sendet keine Kennung. Abschalten unter **Einstellungen → Allgemein → Über MailCove → Nach Updates suchen**; Paket-Builds können die Prüfung mit `UPDATE_CHECK=off ./build.sh` ganz entfernen. Bei Homebrew- und Distributionspaketen verweist der Hinweis auf den Paketmanager. Einen Fehler gefunden? **Fehler melden …** an derselben Stelle zeigt einen bereinigten Diagnosetext (ohne Passwörter, Tokens, Adressen oder Mail-Inhalte), kopiert ihn und öffnet das GitHub-Fehlerformular zum Einfügen.

## Contributing & License

Testers (especially on Linux, Windows, and Android), bug reports, feature discussions, and Pull Requests are warmly welcome!

Licensed under the **MIT License** — see [LICENSE](LICENSE).
