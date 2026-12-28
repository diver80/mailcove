package nativeui

import (
	"net/mail"
	"slices"
	"strings"
	"time"

	"github.com/diver80/mailcove/internal/backend"
)

func (a *App) defaultComposeAccountID(preferred string) string {
	if preferred != "" {
		for _, acc := range a.accounts {
			if acc.ID == preferred {
				return acc.ID
			}
		}
	}
	if a.selectedAccount != "" {
		return a.selectedAccount
	}
	if len(a.accounts) > 0 {
		return a.accounts[0].ID
	}
	return ""
}

func (a *App) composeAccountLabelFor(id string) string {
	for _, acc := range a.accounts {
		if acc.ID == id {
			return a.accountDisplayName(acc.ID)
		}
	}
	if len(a.accounts) > 0 {
		return a.accountDisplayName(a.accounts[0].ID)
	}
	return ""
}

func (a *App) composeAccountSignature(accountID string) string {
	for _, acc := range a.cfg.Direct.Accounts {
		if acc.ID == accountID {
			return strings.TrimSpace(acc.Signature)
		}
	}
	if len(a.cfg.Direct.Accounts) > 0 && accountID == "" {
		return strings.TrimSpace(a.cfg.Direct.Accounts[0].Signature)
	}
	return ""
}

// stripSignatureDelim removes any leading RFC 3676 "--" separator line from a stored
// signature so appending "-- \n" never produces a doubled "-- / --" block.
func stripSignatureDelim(sig string) string {
	s := strings.ReplaceAll(sig, "\r\n", "\n")
	s = strings.TrimSpace(s)
	for {
		lines := strings.SplitN(s, "\n", 2)
		if len(lines) == 0 || strings.TrimSpace(lines[0]) != "--" {
			break
		}
		if len(lines) == 1 {
			return ""
		}
		s = strings.TrimSpace(lines[1])
	}
	return s
}

func appendAccountSignature(body, sig string) string {
	sig = stripSignatureDelim(sig)
	if sig == "" {
		return body
	}
	if strings.TrimSpace(body) == "" {
		return "\n\n-- \n" + sig
	}
	if strings.Contains(body, sig) {
		return body
	}
	return strings.TrimRight(body, "\r\n") + "\n\n-- \n" + sig
}

type composeIdentityChoice struct {
	AccountID  string
	IdentityID string
	Email      string
	Name       string
	Label      string
	Signature  string
}

func (a *App) composeIdentityChoices() []composeIdentityChoice {
	sigByAcc := map[string]string{}
	aliasSigByEmail := map[string]string{}
	for _, acc := range a.cfg.Direct.Accounts {
		sigByAcc[acc.ID] = strings.TrimSpace(acc.Signature)
		for _, al := range acc.Aliases {
			if s := strings.TrimSpace(al.Signature); s != "" {
				aliasSigByEmail[acc.ID+"|"+strings.ToLower(strings.TrimSpace(al.Email))] = s
			}
		}
	}
	var choices []composeIdentityChoice
	for _, acc := range a.accounts {
		if len(acc.Identities) == 0 {
			lbl := a.accountDisplayName(acc.ID)
			choices = append(choices, composeIdentityChoice{
				AccountID:  acc.ID,
				IdentityID: acc.ID + "-id",
				Label:      lbl,
				Signature:  sigByAcc[acc.ID],
			})
			continue
		}
		multiID := len(acc.Identities) > 1
		for i, id := range acc.Identities {
			lbl := a.accountDisplayName(acc.ID)
			if multiID || len(a.accounts) == 1 {
				if id.Email != "" {
					lbl = formatEmailAddress(id.Name, id.Email)
				}
			} else if i > 0 && id.Email != "" {
				lbl = formatEmailAddress(id.Name, id.Email)
			}
			sig := sigByAcc[acc.ID]
			if as, ok := aliasSigByEmail[acc.ID+"|"+strings.ToLower(strings.TrimSpace(id.Email))]; ok && as != "" {
				sig = as
			}
			choices = append(choices, composeIdentityChoice{
				AccountID:  acc.ID,
				IdentityID: id.ID,
				Email:      id.Email,
				Name:       id.Name,
				Label:      lbl,
				Signature:  sig,
			})
		}
	}
	return choices
}

func (a *App) selectComposeIdentity(accountID, preferEmail string) {
	choices := a.composeIdentityChoices()
	if len(choices) == 0 {
		a.composeAccountID = a.defaultComposeAccountID(accountID)
		a.composeAccountLabel = a.composeAccountLabelFor(a.composeAccountID)
		a.composeIdentityID = ""
		a.composeFromEmail = ""
		a.composeFromName = ""
		return
	}
	targetAcc := a.defaultComposeAccountID(accountID)
	wantEmail := strings.ToLower(strings.TrimSpace(preferEmail))
	if wantEmail != "" {
		for _, ch := range choices {
			if (targetAcc == "" || ch.AccountID == targetAcc) && strings.EqualFold(ch.Email, wantEmail) {
				a.composeAccountID = ch.AccountID
				a.composeAccountLabel = ch.Label
				a.composeIdentityID = ch.IdentityID
				a.composeFromEmail = ch.Email
				a.composeFromName = ch.Name
				return
			}
		}
	}
	for _, ch := range choices {
		if ch.AccountID == targetAcc {
			a.composeAccountID = ch.AccountID
			a.composeAccountLabel = ch.Label
			a.composeIdentityID = ch.IdentityID
			a.composeFromEmail = ch.Email
			a.composeFromName = ch.Name
			return
		}
	}
	ch := choices[0]
	a.composeAccountID = ch.AccountID
	a.composeAccountLabel = ch.Label
	a.composeIdentityID = ch.IdentityID
	a.composeFromEmail = ch.Email
	a.composeFromName = ch.Name
}

func (a *App) accountAllEmails(accountID string) map[string]bool {
	out := map[string]bool{}
	for _, acc := range a.cfg.Direct.Accounts {
		if acc.ID == accountID {
			if em := strings.ToLower(strings.TrimSpace(acc.Email)); em != "" {
				out[em] = true
			}
			for _, al := range acc.Aliases {
				if em := strings.ToLower(strings.TrimSpace(al.Email)); em != "" {
					out[em] = true
				}
			}
		}
	}
	for _, acc := range a.accounts {
		if acc.ID == accountID {
			for _, id := range acc.Identities {
				if em := strings.ToLower(strings.TrimSpace(id.Email)); em != "" {
					out[em] = true
				}
			}
		}
	}
	return out
}

// matchedRecipientAlias returns the first identity email of accountID found in to/cc.
func (a *App) matchedRecipientAlias(accountID string, lists ...[]string) string {
	own := a.accountAllEmails(accountID)
	if len(own) == 0 {
		return ""
	}
	for _, list := range lists {
		for _, raw := range list {
			addr := strings.ToLower(strings.TrimSpace(raw))
			if parsed, err := mail.ParseAddress(raw); err == nil && parsed.Address != "" {
				addr = strings.ToLower(strings.TrimSpace(parsed.Address))
			}
			if own[addr] {
				return addr
			}
		}
	}
	return ""
}

func (a *App) initComposeCommon(accountID string) {
	a.picturesSeq++ // a forward still waiting for its pictures must not replace this window
	a.composePicsMissing = ""
	a.selectComposeIdentity(accountID, "")
	a.composeMD = a.composeMDPref && a.composeWYSIWYGAvailable()
	a.composeMDPreview, a.composeMDSwitching, a.composeCcOpen = false, false, false
	a.composeDraftID = ""
	a.composeInReplyTo = ""
	a.composeReferences = ""
	a.composeForwardHTML = ""
	a.composeForwardMsgID = ""
	a.composeForwardFrom = ""
	a.composeForwardDate = ""
	a.composeForwardSubj = ""
	a.composeForwardSep = ""
	a.composeKeepHTML = false
	a.composeAttachments = nil
	a.composeSourceAttachments = nil
	a.composeAttachInput = ""
	a.composeAttachPathOpen = false
	a.resetComposeSuggestions()
	a.composeContactPickerOpen = false
	a.composeContactFilter = ""
	a.disarmComposeSend()
	a.composeNonce = backend.NewIdempotencyKey()
	a.composeSign = 0
	a.composeEncrypt = false
	a.composeCryptoTech = 0
	a.composeReplyEncrypted = false
	a.composeBaseline, a.composeCloseAsk = "", false
	a.composeSnapCache = composeSnapshotCache{}
	a.forgetDraftQuitQuestion()
	a.composeBodyHTML = ""
	a.composeEditorLoadedGen = 0
	a.composeEditorDirty = false
	a.composeDirtyAt = time.Time{}
	a.composePrevSnap = ""
	a.composeAutoSaveLast = time.Time{}
	a.composeAutoSaveSavedAt = time.Time{}
	a.composeAutoSaveBusy = false
	a.composeAutoSaveSnap = ""
	a.composeMissingAttWarn = ""
	a.composeMissingAttAck = false
	a.composeHasDecrypted, a.composePlainWarn, a.composePlainAck = false, false, false
	a.composeWarnSendAt = 0
	a.composeArchive = false
	a.composeTplOpen = false
	a.composeTplName = ""
	a.composeSourceMsg = nil
	a.resetComposeAIState()
	a.composeCaret, a.composeCaretBody, a.composeCaretOK, a.composeCaretApply = 0, "", false, false
	a.composeEditorGen++
	a.composeSessionSeq++
	a.composeOpen = true
	a.composeWindowSeq++
	a.startComposeAutoSaveTicker(a.composeSessionSeq)
	a.syncAuxWindows()
}

// accountAlwaysBCC returns the account's "always BCC" addresses for a BCC field ("" = none).
func (a *App) accountAlwaysBCC(accountID string) string {
	for _, acc := range a.cfg.Direct.Accounts {
		if acc.ID == accountID {
			return strings.Join(splitEmailList(acc.AlwaysBCC), ", ")
		}
	}
	return ""
}

// joinAddressLists adds the addresses of more that list lacks to its end.
func joinAddressLists(list, more string) string {
	seen := map[string]bool{}
	var out []string
	for _, raw := range append(splitEmailList(list), splitEmailList(more)...) {
		if k := emailAddrKey(raw); k == "" || !seen[k] {
			seen[k] = true
			out = append(out, raw)
		}
	}
	return strings.Join(out, ", ")
}

// moveAlwaysBCC swaps the "always BCC" addresses of the account the mail was written from for
// those of the account it is written from now (UI thread).
func (a *App) moveAlwaysBCC(fromAccount, toAccount string) {
	if fromAccount == toAccount {
		return
	}
	drop := map[string]bool{}
	for _, raw := range splitEmailList(a.accountAlwaysBCC(fromAccount)) {
		drop[emailAddrKey(raw)] = true
	}
	kept := slices.DeleteFunc(splitEmailList(a.composeBCC), func(raw string) bool { return drop[emailAddrKey(raw)] })
	a.composeBCC = joinAddressLists(strings.Join(kept, ", "), a.accountAlwaysBCC(toAccount))
}
