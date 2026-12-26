package nativeui

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/backup"
	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/secretstore"
	"github.com/diver80/mailcove/internal/theme"
)

// backupUI is Settings → Devices & MCP → backup file.
type backupUI struct {
	passphrase, repeat string
	show               bool
	noCredentials      bool
	busy               bool
	msg                string
	err                bool
}

func (a *App) backupSay(msg string, isErr bool) {
	b := &a.settings.backup
	b.busy, b.msg, b.err = false, msg, isErr
	if !a.settings.open {
		b.passphrase, b.repeat = "", "" // closed meanwhile
	}
}

func (a *App) backupErrText(err error) string {
	switch {
	case errors.Is(err, backup.ErrWeakPassphrase):
		return a.trf("Das Kennwort braucht mindestens %d Zeichen und darf nicht nur aus wenigen verschiedenen bestehen. Am besten mehrere zufällige Wörter.",
			"The passphrase needs at least %d characters, and not just a few different ones. Several random words work best.", backup.MinPassphrase)
	case errors.Is(err, backup.ErrNotABackup):
		return a.tr("Das ist keine MailCove-Sicherungsdatei.", "This is not a MailCove backup file.")
	case errors.Is(err, backup.ErrNewerVersion):
		return a.tr("Die Sicherung stammt von einer neueren MailCove-Version. Bitte zuerst MailCove aktualisieren.", "The backup was made by a newer MailCove. Please update MailCove first.")
	case errors.Is(err, backup.ErrPassphrase):
		return a.tr("Falsches Kennwort, oder die Datei ist beschädigt.", "Wrong passphrase, or the file is damaged.")
	case errors.Is(err, backup.ErrSecrets):
		return a.tr("Der Schlüsselbund ist gesperrt oder nicht lesbar. Bitte entsperren und noch einmal versuchen. ", "The keyring is locked or cannot be read. Please unlock it and try again. ") + "(" + a.errText(err) + ")"
	}
	return a.errText(err)
}

// ExportBackup asks where to save the backup file and writes it (UI thread).
func (a *App) ExportBackup() {
	b := &a.settings.backup
	if b.busy {
		return
	}
	if err := backup.CheckPassphrase(b.passphrase); err != nil {
		a.backupSay(a.backupErrText(err), true)
		return
	}
	if b.passphrase != b.repeat {
		a.backupSay(a.tr("Die beiden Kennwörter sind verschieden.", "The two passphrases differ."), true)
		return
	}
	name := backup.FileName(clockNow())
	if a.onSaveCopy != nil { // phones: the system asks where to
		a.writeBackup("", name)
		return
	}
	a.pickFile(FilePickRequest{
		Mode: "save", Title: a.tr("Sicherungsdatei speichern", "Save backup file"), DefaultPath: name,
		FilterName: a.tr("MailCove-Sicherung", "MailCove backup"), Extensions: []string{backup.Extension},
	}, func(paths []string) {
		if len(paths) > 0 && paths[0] != "" {
			a.writeBackup(paths[0], name)
			a.notifyUI()
		}
	})
}

// writeBackup writes the file to path, or hands it to the phone's save dialog when path is "".
func (a *App) writeBackup(path, name string) {
	b := &a.settings.backup
	passphrase, credentials, saveCopy, dc := b.passphrase, !b.noCredentials, a.onSaveCopy, a.opts.Direct
	cfg := a.cfg
	if a.opts.ConfigLoader != nil {
		loaded, err := a.opts.ConfigLoader()
		if err != nil {
			a.backupSay(a.errText(err), true)
			return
		}
		cfg = loaded
	}
	b.busy, b.msg = true, ""
	a.goSafe("backupExport", func() {
		missing := 0
		saved, err := func() (string, error) {
			var filters []backend.BackupFilter
			if dc != nil {
				c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				var err error
				if filters, err = dc.ExportFilters(c); err != nil {
					return "", err
				}
			}
			contents, n, err := backup.Build(cfg, secretstore.Default(), filters, credentials)
			if err != nil {
				return "", err
			}
			missing = n
			data, err := backup.Seal(contents, passphrase)
			if err != nil {
				return "", err
			}
			if path != "" {
				return path, writePrivateFile(path, data)
			}
			dir, err := os.MkdirTemp("", "mailcove-backup-")
			if err != nil {
				return "", err
			}
			defer func() { _ = os.RemoveAll(dir) }()
			tmp := filepath.Join(dir, name)
			if err := os.WriteFile(tmp, data, 0o600); err != nil {
				return "", err
			}
			return saveCopy(tmp, name)
		}()
		a.emitUpdate(func() {
			switch {
			case err != nil:
				a.backupSay(a.tr("Sicherung fehlgeschlagen: ", "Backup failed: ")+a.backupErrText(err), true)
			case saved == "": // cancelled in the phone's dialog
				a.backupSay("", false)
			default:
				a.settings.backup.passphrase, a.settings.backup.repeat = "", ""
				msg := a.tr("Gesichert: ", "Saved: ") + filepath.Base(saved) + a.tr(". Ohne das Kennwort lässt sich die Datei nicht öffnen.", ". The file cannot be opened without the passphrase.")
				if missing > 0 {
					msg += " " + a.trf("Achtung: Für %d Konten oder Kalender war kein Passwort gespeichert, es fehlt in der Datei.", "Note: no password was stored for %d accounts or calendars, so it is not in the file.", missing)
				}
				a.backupSay(msg, missing > 0)
			}
		})
	})
}

// writePrivateFile replaces path in one step, readable for the user only.
func writePrivateFile(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".mailcove-backup-*") // 0600
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	_, err = f.Write(data)
	if serr := f.Sync(); err == nil {
		err = serr
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// ImportBackup asks for a backup file and adds what this device lacks (UI thread).
func (a *App) ImportBackup() {
	b := &a.settings.backup
	if b.busy {
		return
	}
	if b.passphrase == "" {
		a.backupSay(a.tr("Bitte zuerst das Kennwort der Sicherungsdatei eingeben.", "Please enter the backup file's passphrase first."), true)
		return
	}
	if a.configLoadErr != "" {
		a.backupSay(a.configLoadErr, true)
		return
	}
	if a.settings.open && a.settingsDirty() {
		// The form is filled again after the import.
		a.backupSay(a.tr("Bitte zuerst die geänderten Einstellungen speichern oder verwerfen.", "Please save or discard the changed settings first."), true)
		return
	}
	a.pickFile(FilePickRequest{
		Mode: "open", Title: a.tr("Sicherungsdatei öffnen", "Open backup file"),
	}, func(paths []string) {
		if len(paths) > 0 && paths[0] != "" {
			a.importBackupFile(paths[0])
			a.notifyUI()
		}
	})
}

func (a *App) importBackupFile(path string) {
	b := &a.settings.backup
	if a.opts.ConfigLoader == nil || a.opts.ConfigSaver == nil {
		return
	}
	passphrase, dc := b.passphrase, a.opts.Direct
	useDefault, load, save := a.usesDefaultConfigStore(), a.opts.ConfigLoader, a.opts.ConfigSaver
	b.busy, b.msg = true, ""
	before := settingsFingerprint(&a.settings)
	a.goSafe("backupImport", func() {
		var res backup.Result
		var cfg config.Config
		saved := false
		err := func() error {
			f, err := os.Open(path)
			if err != nil {
				return err
			}
			data, err := io.ReadAll(io.LimitReader(f, backup.MaxFileSize+1))
			_ = f.Close()
			if err != nil {
				return err
			}
			if len(data) > backup.MaxFileSize {
				return backup.ErrNotABackup
			}
			contents, err := backup.Open(data, passphrase)
			if err != nil {
				return err
			}
			// Once without the lock on the configuration, as the system may ask the user to open the
			// keyring; the second time everything is there, and only the configuration changes.
			current, err := load()
			if err != nil {
				return err
			}
			if _, res, _, err = backup.Merge(contents, current, secretstore.Default()); err != nil {
				return err
			}
			var filters []backend.BackupFilter
			merge := func(c *config.Config) error {
				merged, _, fs, err := backup.Merge(contents, *c, secretstore.Default())
				if err != nil {
					return err
				}
				*c, filters = merged, fs
				return nil
			}
			if useDefault {
				cfg, err = config.Update(merge)
			} else {
				a.cfgMu.Lock()
				if cfg, err = load(); err == nil {
					if err = merge(&cfg); err == nil {
						err = save(cfg)
					}
				}
				a.cfgMu.Unlock()
			}
			if err != nil {
				return err
			}
			saved = true
			if dc == nil {
				return nil
			}
			c, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			res.Filters, err = dc.ImportFilters(c, filters)
			return err
		}()
		a.emitUpdate(func() {
			if saved {
				edited := a.settings.open && settingsFingerprint(&a.settings) != before
				a.applyImportedConfig(cfg)
				if edited {
					a.toast(a.tr("Der Import hat die Einstellungen neu geladen. Was du währenddessen geändert hast, bitte noch einmal eingeben.", "The import loaded the settings again. Please redo what you changed meanwhile."), "warning")
				}
				if r, ok := dc.(interface{ ReloadAccounts() }); ok {
					r.ReloadAccounts()
				}
				if dc != nil {
					a.reloadDirectState(context.Background())
				}
				a.RefreshAll(context.Background())
			}
			if err != nil && saved {
				a.backupSay(a.tr("Konten und Einstellungen sind übernommen, die Filterregeln noch nicht. Ein zweiter Import holt sie nach: ", "Accounts and settings are here, the filter rules are not yet. Importing again adds them: ")+a.errText(err), true)
				return
			}
			if err != nil {
				a.backupSay(a.tr("Import fehlgeschlagen: ", "Import failed: ")+a.backupErrText(err), true)
				return
			}
			a.settings.backup.passphrase, a.settings.backup.repeat = "", ""
			a.backupSay(a.backupResultText(res), false)
		})
	})
}

// applyImportedConfig takes over a config that an import changed, also where the app keeps a copy
// of its own that it would write back: the open settings form, notifications, calendars, theme.
func (a *App) applyImportedConfig(cfg config.Config) {
	a.hiddenCalsLoaded, a.hiddenCalendars = false, nil
	a.applyConfig(cfg)
	a.notifyEnabled = cfg.App.NotifyEnabled == nil || *cfg.App.NotifyEnabled
	a.themeLabel = matchThemeLabel(cfg.Theme, a.themeChoices)
	a.applyPalette(theme.ResolveActive(cfg.Theme))
	a.syncCopilotFromConfig(cfg)
	if a.settings.open {
		tab, b := a.settings.tab, a.settings.backup
		a.stopLANQRSession()
		a.OpenSettings()
		a.settings.tab, a.settings.backup = tab, b
	}
}

func (a *App) backupResultText(r backup.Result) string {
	if r.Nothing() {
		return a.tr("Alles aus der Sicherung ist schon da. Nichts geändert.", "Everything in the backup is here already. Nothing changed.")
	}
	msg := a.trf("Hinzugefügt: %d Konten, %d Kalender/Kontaktquellen, %d Filterregeln, %d Vorlagen, %d Einstellungen. Vorhandenes blieb unverändert.",
		"Added: %d accounts, %d calendar/contact sources, %d filter rules, %d templates, %d settings. What was here stayed as it was.",
		r.Accounts, r.Calendars, r.Filters, r.Templates, r.Settings)
	if r.Credentials > 0 {
		msg += " " + a.trf("%d vorhandene bekamen ihr fehlendes Passwort.", "%d that were here got their missing password.", r.Credentials)
	}
	if r.NeedPassword > 0 {
		msg += " " + a.trf("%d Konten oder Kalender brauchen noch ihr Passwort oder eine Anmeldung.", "%d accounts or calendars still need their password or a sign-in.", r.NeedPassword)
	}
	if r.Skipped > 0 {
		msg += " " + a.trf("%d Konten samt Regeln blieben außen vor, weil ihre Kennung hier zu einem anderen Konto gehört.", "%d accounts and their rules were left out, as their ID belongs to another account here.", r.Skipped)
	}
	return msg
}

func (a *App) renderSettingsBackupSection() {
	b := &a.settings.backup
	a.settingsSection(a.tr("Sicherungsdatei", "Backup File"))
	ui.Text(a.tr(
		"Konten, Einstellungen, Filterregeln, Signaturen und Vorlagen in einer verschlüsselten Datei, zum Aufheben oder für einen neuen Computer. Nicht enthalten: Mails, S/MIME- und PGP-Schlüssel, die Anmeldungen für Google- und Microsoft-Kalender sowie Triage-Aufträge und Scan-Einstellungen. Ein Import ergänzt nur, was hier fehlt.",
		"Accounts, settings, filter rules, signatures and templates in one encrypted file, to keep or for a new computer. Not in it: emails, S/MIME and PGP keys, the Google and Microsoft calendar sign-ins, triage jobs and scan settings. An import only adds what is missing here.",
	)).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
	ui.Column().Key("set-backup").Style(style.Width(style.Fill), style.Padding(10), style.Radius(8), style.Background(style.Palette.Background), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(8)).Children(func() {
		field := func(key string, value *string, label string) {
			a.textInput(value).Password(!b.show).Placeholder(label).Label(label).Key(key).Style(append(phoneTapHeight(), style.Width(style.Fill))...)
		}
		field("backup-pass", &b.passphrase, a.tr("Kennwort der Datei", "Passphrase of the file"))
		field("backup-pass2", &b.repeat, a.tr("Kennwort wiederholen (nur zum Sichern)", "Repeat passphrase (only to back up)"))
		a.checkbox(&b.show, a.tr("Kennwort anzeigen", "Show passphrase")).Key("backup-show")
		a.checkbox(&b.noCredentials, a.tr("Ohne Passwörter und API-Schlüssel sichern", "Back up without passwords and API keys")).Key("backup-nocred")
		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Wrap(true)).Children(func() {
			ui.PrimaryButton(a.tr("Sichern…", "Back up…")).Key("backup-export").Style(phoneTapHeight()...).Disabled(b.busy).OnClick(func() {
				a.ExportBackup()
				a.notifyUI()
			})
			ui.Button(a.tr("Aus Datei übernehmen…", "Import from file…")).Key("backup-import").Style(phoneTapHeight()...).Disabled(b.busy).OnClick(func() {
				a.ImportBackup()
				a.notifyUI()
			})
			if b.busy {
				ui.Spinner()
			}
		})
		if b.msg != "" {
			color := style.Palette.Success
			if b.err {
				color = style.Palette.Danger
			}
			ui.Text(b.msg).Style(style.FontSize(12), style.TextColor(color))
		}
	})
}
