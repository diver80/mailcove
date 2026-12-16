package nativeui

import (
	"errors"
	"reflect"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/safe"
)

func funcPtrEqual(a, b any) bool {
	if a == nil || b == nil {
		return false
	}
	va, vb := reflect.ValueOf(a), reflect.ValueOf(b)
	if va.Kind() != reflect.Func || vb.Kind() != reflect.Func {
		return false
	}
	return va.Pointer() == vb.Pointer()
}

func (a *App) usesDefaultConfigStore() bool {
	return funcPtrEqual(a.opts.ConfigLoader, config.Load) && funcPtrEqual(a.opts.ConfigSaver, config.Save)
}

func (a *App) goSafe(name string, fn func()) {
	safe.Go("ui."+name, fn)
}

func (a *App) setConfigLoadError(err error) {
	if err == nil {
		return
	}
	a.configLoadErr = err.Error()
	var ce *config.CorruptConfigError
	if errors.As(err, &ce) {
		a.configQuarantinePath = ce.QuarantinePath
	}
}

func (a *App) clearConfigLoadError() {
	a.configLoadErr = ""
	a.configQuarantinePath = ""
}

// ConfigLoadError returns the active config load error string (empty when healthy).
func (a *App) ConfigLoadError() string {
	return a.configLoadErr
}

// updateConfig atomically loads, mutates, normalizes, and saves config.json (UI thread).
// It refuses to save whenever a prior or current config load failed so a broken config.json
// is never silently overwritten with defaults.
func (a *App) updateConfig(mutate func(*config.Config) error) (config.Config, error) {
	if a.configLoadErr != "" {
		return a.cfg, errors.New(a.configLoadErr)
	}
	if a.opts.ConfigSaver == nil {
		cfg := a.cfg
		if mutate != nil {
			if err := mutate(&cfg); err != nil {
				return a.cfg, err
			}
		}
		return config.Normalize(cfg), nil
	}
	if a.usesDefaultConfigStore() {
		cfg, err := config.Update(mutate)
		if err != nil {
			if errors.Is(err, config.ErrConfigCorrupt) {
				a.setConfigLoadError(err)
			}
			return a.cfg, err
		}
		a.clearConfigLoadError()
		return cfg, nil
	}
	a.cfgMu.Lock()
	defer a.cfgMu.Unlock()
	if a.opts.ConfigLoader == nil {
		return a.cfg, errors.New("config loader not configured")
	}
	cfg, err := a.opts.ConfigLoader()
	if err != nil {
		a.setConfigLoadError(err)
		return a.cfg, err
	}
	if mutate != nil {
		if err := mutate(&cfg); err != nil {
			return a.cfg, err
		}
	}
	cfg = config.Normalize(cfg)
	if err := a.opts.ConfigSaver(cfg); err != nil {
		return a.cfg, err
	}
	a.clearConfigLoadError()
	return cfg, nil
}

// updateConfigAsync runs an atomic config load-modify-save off the UI thread (used for
// background layout/preference writes such as persistLayoutPrefs). Aborts on any load error.
func (a *App) updateConfigAsync(mutate func(*config.Config) error) {
	if a.configLoadErr != "" || a.opts.ConfigSaver == nil || a.opts.ConfigLoader == nil {
		return
	}
	useDefault := a.usesDefaultConfigStore()
	loadFn := a.opts.ConfigLoader
	saveFn := a.opts.ConfigSaver
	a.goSafe("config.update", func() {
		if useDefault {
			if _, err := config.Update(mutate); err != nil && errors.Is(err, config.ErrConfigCorrupt) {
				a.emitUpdate(func() { a.setConfigLoadError(err) })
			}
			return
		}
		a.cfgMu.Lock()
		cfg, err := loadFn()
		if err != nil {
			a.cfgMu.Unlock()
			a.emitUpdate(func() { a.setConfigLoadError(err) })
			return
		}
		if mutate != nil {
			if merr := mutate(&cfg); merr != nil {
				a.cfgMu.Unlock()
				return
			}
		}
		cfg = config.Normalize(cfg)
		_ = saveFn(cfg)
		a.cfgMu.Unlock()
	})
}

func (a *App) retryLoadConfig() {
	if a.opts.ConfigLoader == nil {
		return
	}
	cfg, err := a.opts.ConfigLoader()
	if err != nil {
		a.setConfigLoadError(err)
		a.toast(a.tr("Konfiguration noch immer ungültig", "Configuration is still invalid"), "error")
		return
	}
	a.clearConfigLoadError()
	a.applyConfig(cfg)
	a.toast(a.tr("Konfiguration erfolgreich geladen", "Configuration loaded successfully"), "success")
}

// renderConfigErrorBanner shows a prominent bilingual warning on both Desktop and Phone
// whenever config.json could not be parsed, explaining that it was preserved and not overwritten.
func (a *App) renderConfigErrorBanner() {
	if a.configLoadErr == "" {
		return
	}
	msg := a.tr(
		"Konfigurationsdatei (config.json) konnte nicht gelesen werden und wurde nicht überschrieben. Änderungen werden nicht gespeichert, bis die Datei repariert ist.",
		"Configuration file (config.json) could not be read and was not overwritten. Changes will not be saved until the file is fixed.",
	)
	detail := a.configLoadErr
	if a.configQuarantinePath != "" {
		detail = a.trf("Sicherungskopie: %s", "Backup copy: %s", a.configQuarantinePath)
	}
	ui.Row().Key("cfg-corrupt-banner").Style(
		style.Width(style.Fill),
		style.Padding(8, 12),
		style.Gap(10),
		style.Align(style.Center),
		style.NoShrink(true),
		style.Background(withAlpha(style.Palette.Danger, 0.16)),
		style.BorderColor(withAlpha(style.Palette.Danger, 0.65)),
		style.BorderWidth(0, 0, 1, 0),
	).Children(func() {
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
			ui.Text(msg).Style(style.FontSize(12), style.FontWeight(style.Bold), style.TextColor(style.Palette.Danger))
			if strings.TrimSpace(detail) != "" {
				ui.Text(detail).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted), style.MaxLines(2))
			}
		})
		ui.Button(a.tr("Erneut laden", "Reload")).Key("cfg-corrupt-retry").Style(style.Padding(4, 10)).OnClick(func() {
			a.retryLoadConfig()
			a.notifyUI()
		})
	})
}

// HasDirtyEncryptedCompose reports whether an open compose session has unsaved edits and
// carries encrypted or decrypted content (which must never be silently saved as an unencrypted draft).
func (a *App) HasDirtyEncryptedCompose() bool {
	return a.composeOpen && a.composeIsSensitive() && a.composeIsDirty()
}

// renderQuitEncryptedComposeModal asks before quitting when an encrypted/decrypted compose
// draft has unsaved changes that cannot be silently auto-saved unencrypted.
func (a *App) renderQuitEncryptedComposeModal() {
	if !a.composeQuitAsk {
		return
	}
	a.modal(&a.composeQuitAsk, func() {
		ui.Column().Style(
			style.Width(a.modalW(480)),
			style.Padding(18),
			style.Radius(12),
			style.Background(style.Palette.Surface),
			style.BorderWidth(1),
			style.BorderColor(style.Palette.Border),
			style.Gap(12),
		).Children(func() {
			a.modalHeader("quit-enc-x", iconLock, a.tr("Verschlüsselte E-Mail nicht gespeichert", "Encrypted email not saved"), "", nil, func() {
				a.composeQuitAsk = false
			})
			ui.Text(a.tr(
				"Der geöffnete Entwurf enthält verschlüsselte oder entschlüsselte Inhalte und wird nicht automatisch unverschlüsselt als Entwurf gespeichert. Wenn du MailCove jetzt beendest, gehen diese Änderungen verloren.",
				"The open compose draft contains encrypted or decrypted content and will not be automatically saved unencrypted as a draft. Quitting MailCove now will discard these changes.",
			)).Style(style.FontSize(12.5), style.TextColor(style.Palette.Text))
			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Justify(style.End)).Children(func() {
				ui.PrimaryButton(a.tr("Zurück zum Entwurf", "Return to draft")).Key("quit-enc-stay").OnClick(func() {
					a.composeQuitAsk = false
					a.notifyUI()
				})
				ui.Button(a.tr("Verwerfen & Beenden", "Discard & Quit")).Key("quit-enc-quit").Style(style.TextColor(style.Palette.Danger)).OnClick(func() {
					a.composeQuitConfirmed = true
					a.composeQuitAsk = false
					a.notifyUI()
					if a.onConfirmQuit != nil {
						a.onConfirmQuit()
					}
				})
			})
		})
	})
}
