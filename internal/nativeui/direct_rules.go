package nativeui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/triage"
)

func (a *App) toggleDirectRule(ctx context.Context, accountID, name string, enabled bool) {
	dc := a.opts.Direct
	if dc == nil {
		return
	}
	go func() {
		c, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		err := dc.ToggleFilter(c, accountID, name, enabled)
		a.emitUpdate(func() {
			if err != nil {
				a.direct.rulesErr = a.errText(err)
				return
			}
			a.reloadDirectState(context.Background())
		})
	}()
}

func (a *App) deleteDirectRule(ctx context.Context, accountID, name string) {
	dc := a.opts.Direct
	if dc == nil {
		return
	}
	go func() {
		c, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		err := dc.DeleteFilter(c, accountID, name)
		a.emitUpdate(func() {
			if err != nil {
				a.direct.rulesErr = a.errText(err)
				return
			}
			a.toast(a.trf("Regel „%s“ gelöscht", "Rule “%s” deleted", name), "info")
			a.reloadDirectState(context.Background())
		})
	}()
}

func (a *App) moveDirectRule(ctx context.Context, accountID, name string, delta int) {
	dc := a.opts.Direct
	if dc == nil {
		return
	}
	go func() {
		c, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		err := dc.MoveFilter(c, accountID, name, delta)
		a.emitUpdate(func() {
			if err != nil {
				a.direct.rulesErr = a.errText(err)
				return
			}
			a.reloadDirectState(context.Background())
		})
	}()
}

func (a *App) runAllDirectRulesNow(ctx context.Context) {
	bc, err := a.client()
	if err != nil {
		a.direct.rulesErr = a.errText(err)
		return
	}
	seenAcc := map[string]bool{}
	var accIDs []string
	for _, r := range a.direct.rules {
		if r.Enabled && r.AccountID != "" && !seenAcc[r.AccountID] {
			seenAcc[r.AccountID] = true
			accIDs = append(accIDs, r.AccountID)
		}
	}
	if len(accIDs) == 0 {
		return
	}
	a.direct.rulesBusy = true
	a.direct.rulesErr = ""
	go func() {
		total := 0
		var firstErr error
		for _, accID := range accIDs {
			c, cancel := context.WithTimeout(ctx, 45*time.Second)
			res, rerr := bc.FilterRun(c, accID, nil)
			cancel()
			if rerr != nil {
				if firstErr == nil {
					firstErr = rerr
				}
				continue
			}
			total += res.Executed
		}
		a.emitUpdate(func() {
			a.direct.rulesBusy = false
			if firstErr != nil && total == 0 {
				a.direct.rulesErr = a.errText(firstErr)
				return
			}
			a.toast(a.trf("Alle Regeln ausgeführt: %d Mail(s) bearbeitet", "All rules executed: %d email(s) matched", total), "success")
			a.RefreshAll(context.Background())
		})
	}()
}

func (a *App) presetAccountID() string {
	if a.selectedAccount != "" {
		return a.selectedAccount
	}
	if len(a.direct.accounts) > 0 {
		return a.direct.accounts[0].AccountID
	}
	if len(a.accounts) > 0 {
		return a.accounts[0].ID
	}
	return ""
}

func (a *App) resolvePresetTargetFolder(accountID, preferred string) string {
	for _, f := range a.folders {
		if (accountID == "" || f.AccountID == accountID) && strings.EqualFold(strings.TrimPrefix(f.Path, "/"), strings.TrimPrefix(preferred, "/")) {
			return strings.TrimPrefix(f.Path, "/")
		}
	}
	for _, f := range a.folders {
		if (accountID == "" || f.AccountID == accountID) && strings.EqualFold(f.Type, "archive") {
			return strings.TrimPrefix(f.Path, "/")
		}
	}
	return preferred
}

func (a *App) installFilterPreset(ctx context.Context, p triage.FilterRulePreset) {
	accID := a.presetAccountID()
	if accID == "" {
		a.direct.rulesErr = a.tr("Kein E-Mail-Konto konfiguriert.", "No email account configured.")
		return
	}
	bc, err := a.client()
	if err != nil {
		a.direct.rulesErr = a.errText(err)
		return
	}
	target := a.resolvePresetTargetFolder(accID, p.DefaultFolder)
	actions := make([]backend.FilterActionSpec, 0, len(p.Actions))
	for _, ac := range p.Actions {
		spec := backend.FilterActionSpec{
			Type:             ac.Type,
			TargetFolderPath: ac.TargetFolderPath,
		}
		if spec.Type == "moveToFolder" {
			spec.TargetFolderPath = target
		}
		actions = append(actions, spec)
	}
	a.direct.rulesBusy = true
	a.direct.rulesErr = ""
	go func() {
		c, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		_, uerr := bc.FilterUpsert(c, backend.FilterUpsertRequest{
			AccountID:  accID,
			Name:       p.Name,
			Enabled:    true,
			MatchAll:   p.MatchAll,
			Conditions: p.Conditions,
			Actions:    actions,
		})
		a.emitUpdate(func() {
			a.direct.rulesBusy = false
			if uerr != nil {
				a.direct.rulesErr = a.errText(uerr)
				return
			}
			a.toast(a.trf("Vorlage „%s“ gespeichert (→ %s)", "Preset “%s” saved (→ %s)", p.Name, target), "success")
			a.reloadDirectState(context.Background())
		})
	}()
}

func (a *App) runDirectRuleNow(ctx context.Context, accountID, name string) {
	bc, err := a.client()
	if err != nil {
		a.direct.rulesErr = a.errText(err)
		return
	}
	a.direct.rulesBusy = true
	a.direct.rulesErr = ""
	go func() {
		c, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		res, err := bc.FilterRun(c, accountID, []string{name})
		a.emitUpdate(func() {
			a.direct.rulesBusy = false
			if err != nil {
				a.direct.rulesErr = a.errText(err)
				return
			}
			a.toast(a.trf("Regel „%s“ ausgeführt: %d Mail(s) bearbeitet", "Rule “%s” executed: %d email(s) matched", name, res.Executed), "success")
			a.RefreshAll(context.Background())
		})
	}()
}

func (a *App) renderDirectRulesTab() {
	d := &a.direct

	ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
		ui.Text(a.tr(
			"Lokale MailCove-Filterregeln laufen automatisch auf neu eintreffenden Posteingangs- und Unterordner-Mails (z. B. INBOX, INBOX/Projekte).",
			"Local MailCove filter rules automatically run on newly arriving inbox and subfolder emails (e.g. INBOX, INBOX/Projects).",
		)).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.Grow(1))
		ui.Button(a.tr("+ Neue Regel", "+ New Rule")).Key("dir-new-rule").OnClick(func() {
			a.openRuleEditor(nil)
		})
		if len(d.rules) > 0 {
			runAllBtn := ui.PrimaryButton(a.tr("Alle jetzt ausführen", "Run All Now")).Key("dir-run-all-rules")
			if d.rulesBusy {
				runAllBtn.Disabled(true)
			}
			runAllBtn.OnClick(func() {
				defer a.notifyUI()
				if !d.rulesBusy {
					a.runAllDirectRulesNow(context.Background())
				}
			})
		}
	})

	if d.rulesErr != "" {
		ui.Text(d.rulesErr).Style(style.FontSize(12), style.TextColor(style.Palette.Danger))
	}

	if issues := triage.FindFilterIssues(d.rules, ""); len(issues) > 0 {
		errCnt := 0
		for _, is := range issues {
			if is.Severity == "error" {
				errCnt++
			}
		}
		if errCnt > 0 {
			ui.Column().Key("dir-rule-issues").Style(style.Width(style.Fill), style.Padding(8, 10), style.Radius(8), style.Background(withAlpha(style.Palette.Warning, 0.12)), style.BorderWidth(1), style.BorderColor(withAlpha(style.Palette.Warning, 0.45)), style.Gap(3)).Children(func() {
				ui.Text(a.trf("Erkannte Regel-Hinweise (%d):", "Detected rule issues (%d):", errCnt)).Style(style.FontSize(11.5), style.FontWeight(style.Bold), style.TextColor(style.Palette.Warning))
				shown := 0
				for _, is := range issues {
					if is.Severity != "error" {
						continue
					}
					ui.Text("• "+is.FilterName+": "+is.Detail).Style(style.FontSize(11.5), style.TextColor(style.Palette.Text))
					shown++
					if shown >= 4 {
						break
					}
				}
			})
		}
	}

	if d.ruleEditOpen {
		a.renderRuleEditorPanel()
	}

	if len(d.rules) == 0 {
		ui.Column().Style(style.Width(style.Fill), style.Padding(18), style.Radius(8), style.Background(style.Palette.Background), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Align(style.Center), style.Justify(style.Center), style.Gap(6)).Children(func() {
			ui.Text(a.tr("Noch keine Filterregeln gespeichert.", "No filter rules saved yet.")).Style(style.FontSize(13), style.FontWeight(style.Bold))
			ui.Text(a.tr("Aktiviere unten eine 1-Klick-Vorlage oder markiere Mails in der Liste → „Quick-Regel“.", "Enable a 1-click preset below or select emails in the list → “Quick Rule”.")).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
		})
	} else {
		accFirst := map[string]int{}
		accLast := map[string]int{}
		for idx, r := range d.rules {
			if _, ok := accFirst[r.AccountID]; !ok {
				accFirst[r.AccountID] = idx
			}
			accLast[r.AccountID] = idx
		}
		for i, flt := range d.rules {
			fCopy := flt
			isFirstForAcc := i == accFirst[fCopy.AccountID]
			isLastForAcc := i == accLast[fCopy.AccountID]
			condSummary := triage.FormatConditionChain(fCopy.Conditions, fCopy.MatchAll, a.uiLang())
			var acts []string
			for _, ac := range fCopy.Actions {
				if ac.TargetFolderPath != "" {
					acts = append(acts, ac.Type+" → "+ac.TargetFolderPath)
				} else {
					acts = append(acts, ac.Type)
				}
			}
			ui.Column().Key(fmt.Sprintf("dir-rule-%d-%s", i, fCopy.Name)).Style(style.Width(style.Fill), style.Padding(10, 12), style.Radius(8), style.Background(style.Palette.Background), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(6)).Children(func() {
				ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(6)).Children(func() {
					ui.Text(fCopy.Name).Style(style.FontSize(13), style.FontWeight(style.Bold), style.Grow(1), style.SingleLine(true))
					if fCopy.AccountID != "" {
						pillBadge(a.accountDisplayName(fCopy.AccountID), style.Palette.Surface, style.Palette.TextMuted)
					}
					if fCopy.Enabled {
						pillBadge(a.tr("Aktiv", "Active"), withAlpha(style.Palette.Success, 0.18), style.Palette.Success)
					} else {
						pillBadge(a.tr("Pausiert", "Paused"), style.Palette.Surface, style.Palette.TextMuted)
					}
					ui.Button("↑").Key(fmt.Sprintf("dir-rup-%d", i)).Tooltip(a.tr("Nach oben", "Move up")).Style(style.Padding(2, 6)).Disabled(isFirstForAcc).OnClick(func() {
						a.moveDirectRule(context.Background(), fCopy.AccountID, fCopy.Name, -1)
					})
					ui.Button("↓").Key(fmt.Sprintf("dir-rdn-%d", i)).Tooltip(a.tr("Nach unten", "Move down")).Style(style.Padding(2, 6)).Disabled(isLastForAcc).OnClick(func() {
						a.moveDirectRule(context.Background(), fCopy.AccountID, fCopy.Name, 1)
					})
					toggleLbl := a.tr("Pausieren", "Pause")
					if !fCopy.Enabled {
						toggleLbl = a.tr("Aktivieren", "Enable")
					}
					ui.Button(toggleLbl).Key(fmt.Sprintf("dir-rtog-%d", i)).OnClick(func() {
						a.toggleDirectRule(context.Background(), fCopy.AccountID, fCopy.Name, !fCopy.Enabled)
					})
					runBtn := ui.Button(a.tr("Ausführen", "Run")).Key(fmt.Sprintf("dir-rrun-%d", i))
					if d.rulesBusy {
						runBtn.Disabled(true)
					}
					runBtn.OnClick(func() {
						defer a.notifyUI()
						if !d.rulesBusy {
							a.runDirectRuleNow(context.Background(), fCopy.AccountID, fCopy.Name)
						}
					})
					iconBtn(fmt.Sprintf("dir-redit-%d", i), iconPen, a.tr("Regel bearbeiten", "Edit rule"), style.Color{}, false).OnClick(func() {
						a.openRuleEditor(&fCopy)
						a.notifyUI()
					})
					iconBtn(fmt.Sprintf("dir-rdel-%d", i), iconTrash, a.tr("Regel löschen", "Delete rule"), style.Palette.Danger, false).OnClick(func() {
						a.armDestructive("rule", fCopy.AccountID+"\x00"+fCopy.Name)
						a.notifyUI()
					})
				})
				if a.destructiveArmed("rule", fCopy.AccountID+"\x00"+fCopy.Name) {
					a.renderDestructiveConfirm(fmt.Sprintf("dir-rdel-box-%d", i), a.trf(
						"Filterregel „%s“ löschen? Ihre Bedingungen und Aktionen gehen verloren und können nicht wiederhergestellt werden. Bereits sortierte E-Mails bleiben, wo sie sind.",
						"Delete filter rule “%s”? Its conditions and actions are lost and cannot be restored. Emails it already sorted stay where they are.",
						fCopy.Name,
					), a.tr("Regel endgültig löschen", "Delete rule for good"), func() {
						a.deleteDirectRule(context.Background(), fCopy.AccountID, fCopy.Name)
					})
				}
				if condSummary != "" {
					ui.Text(condSummary).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
				}
				if len(acts) > 0 {
					ui.Text("→ "+strings.Join(acts, ", ")).Style(style.FontSize(11.5), style.TextColor(style.Palette.Accent))
				}
			})
		}
	}

	// Curated 1-click preset rules (Atlassian Access/App requests, Backups/Sandbox, Server updates).
	ui.Divider()
	ui.Text(a.tr("Regel-Vorlagen (1-Klick)", "Rule Presets (1-Click)")).Style(style.FontSize(13), style.FontWeight(style.Bold))
	accID := a.presetAccountID()
	existingNames := make(map[string]bool, len(d.rules))
	for _, r := range d.rules {
		existingNames[strings.ToLower(strings.TrimSpace(r.Name))] = true
	}
	for _, preset := range triage.BuiltinFilterPresets(a.uiLang(), "") {
		pCopy := preset
		target := a.resolvePresetTargetFolder(accID, pCopy.DefaultFolder)
		installed := existingNames[strings.ToLower(strings.TrimSpace(pCopy.Name))]
		ui.Row().Key("dir-preset-"+pCopy.ID).Style(style.Width(style.Fill), style.Padding(8, 10), style.Radius(8), style.Background(style.Palette.Background), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(10), style.Align(style.Center)).Children(func() {
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
				ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
					ui.Text(pCopy.Name).Style(style.FontSize(12.5), style.FontWeight(style.Bold), style.SingleLine(true))
					pillBadge("→ "+target, style.Palette.Surface, style.Palette.TextMuted)
				})
				ui.Text(pCopy.Description).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
			})
			lbl := a.tr("Hinzufügen", "Add")
			if installed {
				lbl = a.tr("Aktualisieren", "Update")
			}
			btn := ui.Button(lbl).Key("dir-preset-add-" + pCopy.ID)
			if d.rulesBusy || accID == "" {
				btn.Disabled(true)
			}
			btn.OnClick(func() {
				defer a.notifyUI()
				if !d.rulesBusy && accID != "" {
					a.installFilterPreset(context.Background(), pCopy)
				}
			})
		})
	}
}

// --- Everyday Mail Actions (Attachments, .ics Invites, Spam, Folders, Empty Trash) ---
