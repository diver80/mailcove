package nativeui

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/triage"
)

type ruleOptionPair struct {
	key     string
	labelDE string
	labelEN string
}

var (
	ruleFields = []ruleOptionPair{
		{key: "from", labelDE: "Von", labelEN: "From"},
		{key: "to", labelDE: "An", labelEN: "To"},
		{key: "cc", labelDE: "CC", labelEN: "CC"},
		{key: "toOrCc", labelDE: "An / CC", labelEN: "To or CC"},
		{key: "allAddresses", labelDE: "Alle Adressen", labelEN: "All addresses"},
		{key: "subject", labelDE: "Betreff", labelEN: "Subject"},
		{key: "body", labelDE: "Nachrichtentext", labelEN: "Body"},
		{key: "header", labelDE: "Header-Feld", labelEN: "Header"},
		{key: "attachment", labelDE: "Anhang-Name", labelEN: "Attachment"},
	}
	ruleOperators = []ruleOptionPair{
		{key: "contains", labelDE: "enthält", labelEN: "contains"},
		{key: "doesNotContain", labelDE: "enthält nicht", labelEN: "does not contain"},
		{key: "is", labelDE: "ist gleich", labelEN: "is"},
		{key: "isNot", labelDE: "ist nicht", labelEN: "is not"},
		{key: "beginsWith", labelDE: "beginnt mit", labelEN: "begins with"},
		{key: "endsWith", labelDE: "endet mit", labelEN: "ends with"},
		{key: "regex", labelDE: "Regex (passt)", labelEN: "matches regex"},
		{key: "notRegex", labelDE: "Regex (nicht)", labelEN: "does not match regex"},
		{key: "isEmpty", labelDE: "ist leer", labelEN: "is empty"},
		{key: "isNotEmpty", labelDE: "ist nicht leer", labelEN: "is not empty"},
	}
)

func optionLabels(pairs []ruleOptionPair, lang string) ([]string, map[string]string, map[string]string) {
	labels := make([]string, 0, len(pairs))
	keyToLabel := make(map[string]string, len(pairs))
	labelToKey := make(map[string]string, len(pairs))
	for _, p := range pairs {
		lbl := p.labelDE
		if lang == "en" {
			lbl = p.labelEN
		}
		labels = append(labels, lbl)
		keyToLabel[p.key] = lbl
		labelToKey[lbl] = p.key
	}
	return labels, keyToLabel, labelToKey
}

func (a *App) accountFolderPathsForPicker(accID string) []string {
	seen := map[string]bool{}
	var paths []string
	for _, f := range a.folders {
		if accID != "" && f.AccountID != accID {
			continue
		}
		p := cleanFolderPath(f.Path)
		if p == "" {
			continue
		}
		low := strings.ToLower(p)
		if !seen[low] {
			seen[low] = true
			paths = append(paths, p)
		}
	}
	sort.Slice(paths, func(i, j int) bool {
		return strings.ToLower(paths[i]) < strings.ToLower(paths[j])
	})
	return paths
}

func (a *App) openRuleEditor(existing *triage.NativeFilter) {
	d := &a.direct
	d.rulesErr = ""
	d.ruleEditOpen = true
	d.ruleEditPreviewDone = false
	d.ruleEditPreviewCount = 0
	d.ruleEditPreviewTotal = 0
	d.ruleEditPreviewHits = nil
	d.ruleEditPreviewNote = ""
	d.ruleEditAccountMap = make(map[string]string)
	var accLabels []string
	for _, acc := range a.accounts {
		lbl := acc.Name
		if lbl == "" {
			lbl = acc.ID
		}
		d.ruleEditAccountMap[lbl] = acc.ID
		accLabels = append(accLabels, lbl)
	}
	if len(accLabels) == 0 {
		for _, acc := range d.accounts {
			lbl := acc.Email
			if lbl == "" {
				lbl = acc.AccountID
			}
			d.ruleEditAccountMap[lbl] = acc.AccountID
			accLabels = append(accLabels, lbl)
		}
	}

	if existing == nil {
		d.ruleEditOrigName = ""
		d.ruleEditOrigAccID = ""
		d.ruleEditName = ""
		d.ruleEditEnabled = true
		d.ruleEditMatchMode = 0
		d.ruleEditConds = []triage.NativeCondition{{Field: "from", Op: "contains", Value: "", BooleanAnd: true}}
		d.ruleEditMarkRead = false
		d.ruleEditAddStar = false
		d.ruleEditMove = true
		d.ruleEditMoveFolder = "Archives"
		d.ruleEditCopy = false
		d.ruleEditCopyFolder = ""
		d.ruleEditJunk = false
		d.ruleEditDelete = false
		d.ruleEditStop = false
		targetAcc := a.presetAccountID()
		d.ruleEditAccountLbl = ""
		for _, lbl := range accLabels {
			if d.ruleEditAccountMap[lbl] == targetAcc || d.ruleEditAccountLbl == "" {
				d.ruleEditAccountLbl = lbl
			}
		}
		return
	}

	d.ruleEditOrigName = existing.Name
	d.ruleEditOrigAccID = existing.AccountID
	d.ruleEditName = existing.Name
	d.ruleEditEnabled = existing.Enabled
	if existing.MatchAll {
		d.ruleEditMatchMode = 0
	} else {
		d.ruleEditMatchMode = 1
	}
	d.ruleEditConds = make([]triage.NativeCondition, len(existing.Conditions))
	copy(d.ruleEditConds, existing.Conditions)
	if len(d.ruleEditConds) == 0 {
		d.ruleEditConds = []triage.NativeCondition{{Field: "from", Op: "contains", Value: "", BooleanAnd: true}}
	}
	d.ruleEditMarkRead = false
	d.ruleEditAddStar = false
	d.ruleEditMove = false
	d.ruleEditMoveFolder = ""
	d.ruleEditCopy = false
	d.ruleEditCopyFolder = ""
	d.ruleEditJunk = false
	d.ruleEditDelete = false
	d.ruleEditStop = false
	for _, ac := range existing.Actions {
		switch ac.Type {
		case "markRead":
			d.ruleEditMarkRead = true
		case "addStar":
			d.ruleEditAddStar = true
		case "moveToFolder":
			d.ruleEditMove = true
			d.ruleEditMoveFolder = ac.TargetFolderPath
		case "copyToFolder":
			d.ruleEditCopy = true
			d.ruleEditCopyFolder = ac.TargetFolderPath
		case "junk":
			d.ruleEditJunk = true
		case "delete":
			d.ruleEditDelete = true
		case "stopExecution":
			d.ruleEditStop = true
		}
	}
	d.ruleEditAccountLbl = ""
	for _, lbl := range accLabels {
		if d.ruleEditAccountMap[lbl] == existing.AccountID {
			d.ruleEditAccountLbl = lbl
			break
		}
	}
	if d.ruleEditAccountLbl == "" && len(accLabels) > 0 {
		d.ruleEditAccountLbl = accLabels[0]
	}
}

func (a *App) sanitizedRuleConditions() []triage.NativeCondition {
	var conds []triage.NativeCondition
	for _, cd := range a.direct.ruleEditConds {
		op := strings.TrimSpace(cd.Op)
		if op == "" {
			op = "contains"
		}
		val := strings.TrimSpace(cd.Value)
		if val == "" && op != "isEmpty" && op != "isNotEmpty" {
			continue
		}
		field := strings.TrimSpace(cd.Field)
		if field == "" {
			field = "from"
		}
		headerName := strings.TrimSpace(cd.HeaderName)
		if field == "header" && headerName == "" {
			continue
		}
		conds = append(conds, triage.NativeCondition{
			Field:      field,
			HeaderName: headerName,
			Op:         op,
			Value:      val,
			BooleanAnd: cd.BooleanAnd,
		})
	}
	return conds
}

func (a *App) runRuleEditorPreview() {
	d := &a.direct
	conds := a.sanitizedRuleConditions()
	d.ruleEditPreviewNote = ""
	if len(conds) == 0 {
		d.ruleEditPreviewDone = true
		d.ruleEditPreviewCount = 0
		d.ruleEditPreviewTotal = len(a.messages)
		d.ruleEditPreviewHits = nil
		return
	}
	for _, cd := range conds {
		switch strings.ToLower(strings.TrimSpace(cd.Field)) {
		case "body", "header", "attachment", "attachments":
			d.ruleEditPreviewNote = a.tr(
				"Hinweis: Die Live-Vorschau prüft nur geladene Listen-Header — Bedingungen auf Text/Header/Anhänge werden erst beim Ausführen vollständig geprüft.",
				"Note: Preview checks loaded list headers only — body/header/attachment conditions are fully evaluated when running the rule.",
			)
		}
	}
	accID := d.ruleEditAccountMap[d.ruleEditAccountLbl]
	if accID == "" {
		accID = d.ruleEditOrigAccID
	}
	inputs := make([]triage.MessageInput, 0, len(a.messages))
	marked := make(map[string]bool, len(a.messages))
	for _, m := range a.messages {
		if accID != "" && m.AccountID != accID {
			continue
		}
		marked[m.ID] = true
		inputs = append(inputs, triage.MessageInput{
			ID:        m.ID,
			AccountID: m.AccountID,
			Folder:    m.Folder,
			Subject:   m.Subject,
			From:      m.From,
			To:        m.To,
			CC:        m.CC,
			Date:      m.Date,
			Unread:    m.Unread,
		})
	}
	rep := triage.EvaluateQuickRulePreview(conds, d.ruleEditMatchMode == 0, marked, inputs, "")
	d.ruleEditPreviewDone = true
	d.ruleEditPreviewCount = rep.MarkedMatched
	d.ruleEditPreviewTotal = rep.MarkedTotal
	d.ruleEditPreviewHits = nil
	for _, sample := range rep.MarkedItems {
		if !sample.Matched {
			continue
		}
		line := sample.From
		if sample.Subject != "" {
			line += " — " + sample.Subject
		}
		d.ruleEditPreviewHits = append(d.ruleEditPreviewHits, line)
		if len(d.ruleEditPreviewHits) >= 4 {
			break
		}
	}
}

func (a *App) buildRuleEditorRequest() (backend.FilterUpsertRequest, error) {
	d := &a.direct
	name := strings.TrimSpace(d.ruleEditName)
	if name == "" {
		return backend.FilterUpsertRequest{}, fmt.Errorf("%s", a.tr("Bitte einen Regelnamen eingeben.", "Please enter a rule name."))
	}
	accID := d.ruleEditAccountMap[d.ruleEditAccountLbl]
	if accID == "" {
		accID = d.ruleEditOrigAccID
	}
	if accID == "" {
		accID = a.presetAccountID()
	}
	if accID == "" {
		return backend.FilterUpsertRequest{}, fmt.Errorf("%s", a.tr("Kein E-Mail-Konto ausgewählt.", "No email account selected."))
	}
	conds := a.sanitizedRuleConditions()
	if len(conds) == 0 {
		return backend.FilterUpsertRequest{}, fmt.Errorf("%s", a.tr("Bitte mindestens eine gültige Bedingung angeben (bei Header auch den Header-Namen).", "Please provide at least one valid condition (including header name for Header rules)."))
	}
	var actions []backend.FilterActionSpec
	if d.ruleEditMarkRead {
		actions = append(actions, backend.FilterActionSpec{Type: "markRead"})
	}
	if d.ruleEditAddStar {
		actions = append(actions, backend.FilterActionSpec{Type: "addStar"})
	}
	if d.ruleEditCopy {
		folder := strings.TrimSpace(d.ruleEditCopyFolder)
		if folder == "" {
			return backend.FilterUpsertRequest{}, fmt.Errorf("%s", a.tr("Bitte einen Zielordner für Kopie angeben.", "Please specify a target folder for copy."))
		}
		actions = append(actions, backend.FilterActionSpec{Type: "copyToFolder", TargetFolderPath: folder})
	}
	if d.ruleEditMove {
		folder := strings.TrimSpace(d.ruleEditMoveFolder)
		if folder == "" {
			return backend.FilterUpsertRequest{}, fmt.Errorf("%s", a.tr("Bitte einen Zielordner angeben.", "Please enter a target folder."))
		}
		actions = append(actions, backend.FilterActionSpec{Type: "moveToFolder", TargetFolderPath: folder})
	}
	if d.ruleEditJunk {
		actions = append(actions, backend.FilterActionSpec{Type: "junk"})
	}
	if d.ruleEditDelete {
		actions = append(actions, backend.FilterActionSpec{Type: "delete"})
	}
	if d.ruleEditStop {
		actions = append(actions, backend.FilterActionSpec{Type: "stopExecution"})
	}
	if len(actions) == 0 {
		return backend.FilterUpsertRequest{}, fmt.Errorf("%s", a.tr("Bitte mindestens eine Aktion auswählen.", "Please select at least one action."))
	}
	if len(conds) > 0 {
		// Normalize first condition's BooleanAnd to match mode so explicit grouping never desyncs.
		conds[0].BooleanAnd = d.ruleEditMatchMode == 0
	}
	mode := "create"
	if d.ruleEditOrigName != "" && d.ruleEditOrigAccID == accID {
		mode = "update"
	}
	return backend.FilterUpsertRequest{
		AccountID:    accID,
		Name:         name,
		ExistingName: d.ruleEditOrigName,
		Enabled:      d.ruleEditEnabled,
		MatchAll:     d.ruleEditMatchMode == 0,
		Conditions:   conds,
		Actions:      actions,
		Mode:         mode,
	}, nil
}

func (a *App) saveRuleEditor(ctx context.Context) {
	d := &a.direct
	req, err := a.buildRuleEditorRequest()
	if err != nil {
		d.rulesErr = err.Error()
		return
	}
	bc, cerr := a.client()
	if cerr != nil {
		d.rulesErr = a.errText(cerr)
		return
	}
	origName := d.ruleEditOrigName
	origAcc := d.ruleEditOrigAccID
	movedAccount := origName != "" && origAcc != "" && origAcc != req.AccountID

	d.rulesBusy = true
	d.rulesErr = ""
	go func() {
		c, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		_, uerr := bc.FilterUpsert(c, req)
		if uerr == nil && movedAccount && a.opts.Direct != nil {
			_ = a.opts.Direct.DeleteFilter(c, origAcc, origName)
		}
		a.emitUpdate(func() {
			a.direct.rulesBusy = false
			if uerr != nil {
				a.direct.rulesErr = a.errText(uerr)
				return
			}
			a.direct.ruleEditOpen = false
			a.toast(a.trf("Filterregel „%s“ gespeichert", "Filter rule “%s” saved", req.Name), "success")
			a.reloadDirectState(context.Background())
		})
	}()
}

func (a *App) renderRuleFolderTarget(keyPrefix, accID string, folder *string) {
	paths := a.accountFolderPathsForPicker(accID)
	customLbl := a.tr("(Pfad manuell…)", "(Custom path…)")
	opts := append([]string(nil), paths...)
	opts = append(opts, customLbl)
	sel := customLbl
	for _, p := range paths {
		if strings.EqualFold(p, strings.TrimSpace(*folder)) {
			sel = p
			break
		}
	}
	phone := a.isPhone()
	if len(paths) > 0 {
		pick := a.selectValue(sel, opts, func(v string) {
			if v != customLbl {
				*folder = v
			}
		}).Key(keyPrefix + "-pick")
		if phone {
			pick.Style(s.Width(s.Fill))
		} else {
			pick.Style(s.Width(200))
		}
	}
	in := a.textInput(folder).Placeholder("INBOX/atlassian/done")
	in.Key(keyPrefix + "-in")
	if phone {
		in.Style(s.Width(s.Fill))
	} else {
		in.Style(s.Grow(1))
	}
}

func (a *App) renderRuleEditorPanel() {
	d := &a.direct
	title := a.tr("Neue Filterregel erstellen", "Create New Filter Rule")
	if d.ruleEditOrigName != "" {
		title = a.trf("Filterregel bearbeiten: %s", "Edit Filter Rule: %s", d.ruleEditOrigName)
	}
	lang := a.uiLang()
	fieldLabels, fieldKeyToLbl, fieldLblToKey := optionLabels(ruleFields, lang)
	opLabels, opKeyToLbl, opLblToKey := optionLabels(ruleOperators, lang)
	accID := d.ruleEditAccountMap[d.ruleEditAccountLbl]
	if accID == "" {
		accID = d.ruleEditOrigAccID
	}

	ui.Column().Key("dir-rule-editor").Style(s.Width(s.Fill), s.Padding(12), s.Radius(8), s.Background(s.Palette.Background), s.BorderWidth(1), s.BorderColor(s.Palette.Accent), s.Gap(8)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Text(title).Style(s.FontSize(13), s.FontWeight(s.Bold), s.Grow(1))
			ui.Button("✕").Key("re-x").Style(s.Padding(2, 7)).OnClick(func() {
				d.ruleEditOpen = false
				a.notifyUI()
			})
		})

		// A phone stacks what sits side by side on the desktop: its width takes one field a line.
		phone := a.isPhone()
		line := func(key string, fn func()) {
			if phone {
				ui.Column().Key(key).Style(s.Width(s.Fill), s.Gap(6)).Children(fn)
			} else {
				ui.Row().Key(key).Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(fn)
			}
		}
		// sized gives a control its desktop width, or the phone's full one.
		sized := func(e ui.Element, w float32) ui.Element {
			if phone {
				return e.Style(s.Width(s.Fill))
			}
			return e.Style(s.Width(w))
		}
		line("re-name-row", func() {
			name := a.textInput(&d.ruleEditName).Placeholder(a.tr("Regelname…", "Rule name…"))
			name.Key("re-name")
			if phone {
				name.Style(s.Width(s.Fill))
			} else {
				name.Style(s.Grow(1))
			}
			if len(d.ruleEditAccountMap) > 1 {
				labels := make([]string, 0, len(d.ruleEditAccountMap))
				for lbl := range d.ruleEditAccountMap {
					labels = append(labels, lbl)
				}
				sort.Strings(labels)
				acc := a.selectBox(&d.ruleEditAccountLbl, labels).Key("re-acc")
				if phone {
					acc.Style(s.Width(s.Fill))
				} else {
					acc.Style(s.Width(190))
				}
			}
			a.checkbox(&d.ruleEditEnabled, a.tr("Aktiv", "Enabled")).Key("re-en")
		})

		line("re-match-row", func() {
			ui.Text(a.tr("Verknüpfung:", "Match:")).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
			matchLabels := []string{a.tr("Alle Bedingungen (UND)", "All conditions (AND)"), a.tr("Mind. eine (ODER)", "Any condition (OR)")}
			applyMatchMode := func(mode int) {
				d.ruleEditMatchMode = mode
				isAnd := mode == 0
				for idx := range d.ruleEditConds {
					d.ruleEditConds[idx].BooleanAnd = isAnd
				}
			}
			if phone {
				lbl := matchLabels[min(max(d.ruleEditMatchMode, 0), 1)]
				a.selectValue(lbl, matchLabels, func(v string) {
					if v == matchLabels[1] {
						applyMatchMode(1)
					} else {
						applyMatchMode(0)
					}
				}).Key("re-match-sel").Style(s.Width(s.Fill))
			} else {
				a.segmented(&d.ruleEditMatchMode, matchLabels...).Key("re-match").OnChange(func() {
					applyMatchMode(d.ruleEditMatchMode)
					a.notifyUI()
				})
			}
		})

		ui.Column().Key("re-conds").Style(s.Width(s.Fill), s.Gap(5)).Children(func() {
			for i := range d.ruleEditConds {
				idx := i
				cd := &d.ruleEditConds[idx]
				fieldOpValue := func() {
					fLbl := fieldKeyToLbl[cd.Field]
					if fLbl == "" {
						fLbl = fieldLabels[0]
					}
					sized(a.selectValue(fLbl, fieldLabels, func(v string) {
						if k, ok := fieldLblToKey[v]; ok && idx < len(d.ruleEditConds) {
							d.ruleEditConds[idx].Field = k
						}
					}).Key(fmt.Sprintf("re-cf-%d", idx)), 130)
					if cd.Field == "header" {
						hdrIn := a.textInput(&cd.HeaderName).Placeholder("X-Header / List-Id")
						sized(hdrIn.Key(fmt.Sprintf("re-ch-%d", idx)), 120)
					}
					oLbl := opKeyToLbl[cd.Op]
					if oLbl == "" {
						oLbl = opLabels[0]
					}
					sized(a.selectValue(oLbl, opLabels, func(v string) {
						if k, ok := opLblToKey[v]; ok && idx < len(d.ruleEditConds) {
							d.ruleEditConds[idx].Op = k
						}
					}).Key(fmt.Sprintf("re-co-%d", idx)), 135)
					if cd.Op != "isEmpty" && cd.Op != "isNotEmpty" {
						v := a.textInput(&cd.Value).Placeholder(a.tr("Wert (z. B. atlassian.net)", "Value (e.g. atlassian.net)"))
						v.Key(fmt.Sprintf("re-cv-%d", idx))
						if phone {
							v.Style(s.Width(s.Fill))
						} else {
							v.Style(s.Grow(1))
						}
					} else if !phone {
						ui.Spacer()
					}
				}
				andRemove := func() {
					if d.ruleEditMatchMode == 1 && idx > 0 {
						andLbl := a.tr("ODER", "OR")
						if cd.BooleanAnd {
							andLbl = a.tr("UND", "AND")
						}
						ui.Button(andLbl).Key(fmt.Sprintf("re-cb-%d", idx)).Style(s.Padding(2, 6)).OnClick(func() {
							if idx < len(d.ruleEditConds) {
								d.ruleEditConds[idx].BooleanAnd = !d.ruleEditConds[idx].BooleanAnd
								a.notifyUI()
							}
						})
					}
					if len(d.ruleEditConds) > 1 {
						ui.Button("✕").Key(fmt.Sprintf("re-cd-%d", idx)).Style(s.Padding(2, 6)).OnClick(func() {
							if idx < len(d.ruleEditConds) {
								d.ruleEditConds = append(d.ruleEditConds[:idx], d.ruleEditConds[idx+1:]...)
								a.notifyUI()
							}
						})
					}
				}
				if phone {
					// Field, operator and value one below the other in a card, AND/OR and ✕ beside
					// its number.
					ui.Column().Key(fmt.Sprintf("re-c-%d", idx)).Style(s.Width(s.Fill), s.Gap(6), s.Padding(8), s.Radius(6), s.BorderWidth(1), s.BorderColor(s.Palette.Border)).Children(func() {
						ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
							ui.Text(a.trf("Bedingung %d", "Condition %d", idx+1)).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.Grow(1))
							andRemove()
						})
						fieldOpValue()
					})
					continue
				}
				ui.Row().Key(fmt.Sprintf("re-c-%d", idx)).Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
					fieldOpValue()
					andRemove()
				})
			}
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Wrap(true), s.Align(s.Center)).Children(func() {
				ui.Button(a.tr("+ Bedingung", "+ Condition")).Key("re-cadd").Style(s.Padding(3, 8)).OnClick(func() {
					d.ruleEditConds = append(d.ruleEditConds, triage.NativeCondition{Field: "subject", Op: "contains", Value: "", BooleanAnd: d.ruleEditMatchMode == 0})
					a.notifyUI()
				})
				ui.Button(a.tr("Vorschau testen (geladene Mails)", "Preview on loaded emails")).Key("re-test").Style(s.Padding(3, 8)).OnClick(func() {
					a.runRuleEditorPreview()
					a.notifyUI()
				})
			})
		})

		if d.ruleEditPreviewDone {
			ui.Column().Key("re-pv-box").Style(s.Width(s.Fill), s.Padding(8, 10), s.Radius(6), s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Gap(3)).Children(func() {
				ui.Text(a.trf("Vorschau: %d von %d geladenen Mails getroffen", "Preview: %d of %d loaded emails matched", d.ruleEditPreviewCount, d.ruleEditPreviewTotal)).
					Style(s.FontSize(11.5), s.FontWeight(s.Bold), s.TextColor(s.Palette.Accent))
				if d.ruleEditPreviewNote != "" {
					ui.Text(d.ruleEditPreviewNote).Style(s.FontSize(11), s.TextColor(s.Palette.Warning))
				}
				for _, hit := range d.ruleEditPreviewHits {
					ui.Text("• "+hit).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
				}
			})
		}

		ui.Divider()
		ui.Text(a.tr("Aktionen:", "Actions:")).Style(s.FontSize(11.5), s.FontWeight(s.Bold), s.TextColor(s.Palette.TextMuted))
		ui.Row().Style(s.Width(s.Fill), s.Gap(12), s.Wrap(true), s.Align(s.Center)).Children(func() {
			a.checkbox(&d.ruleEditMarkRead, a.tr("Als gelesen markieren", "Mark as read")).Key("re-a-read")
			a.checkbox(&d.ruleEditAddStar, a.tr("Mit Stern markieren", "Add star")).Key("re-a-star")
			a.checkbox(&d.ruleEditJunk, a.tr("Als Spam verschieben", "Move to Spam")).Key("re-a-junk")
			a.checkbox(&d.ruleEditDelete, a.tr("Löschen", "Delete")).Key("re-a-del")
			a.checkbox(&d.ruleEditStop, a.tr("Weitere Regeln stoppen", "Stop further rules")).Key("re-a-stop")
		})
		line("re-a-move-row", func() {
			sized(a.checkbox(&d.ruleEditMove, a.tr("Verschieben nach:", "Move to folder:")).Key("re-a-move"), 150)
			if d.ruleEditMove {
				a.renderRuleFolderTarget("re-mv", accID, &d.ruleEditMoveFolder)
			}
		})
		line("re-a-copy-row", func() {
			sized(a.checkbox(&d.ruleEditCopy, a.tr("Kopieren nach:", "Copy to folder:")).Key("re-a-copy"), 150)
			if d.ruleEditCopy {
				a.renderRuleFolderTarget("re-cp", accID, &d.ruleEditCopyFolder)
			}
		})

		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Spacer()
			ui.Button(a.tr("Abbrechen", "Cancel")).Key("re-cancel").OnClick(func() {
				d.ruleEditOpen = false
				a.notifyUI()
			})
			saveBtn := ui.PrimaryButton(a.tr("Regel speichern", "Save Rule")).Key("re-save")
			if d.rulesBusy {
				saveBtn.Disabled(true)
			}
			saveBtn.OnClick(func() {
				if !d.rulesBusy {
					a.saveRuleEditor(context.Background())
				}
			})
		})
	})
}
