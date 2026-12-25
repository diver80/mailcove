package nativeui

import (
	"hash/fnv"
	"strings"

	"github.com/egoist/mygo/style"

	"github.com/diver80/mailcove/internal/config"
)

// accountColorHex returns the normalized "#rrggbb" color for accountID (UI thread):
// an explicit user-configured DirectAccount.Color takes precedence; otherwise a deterministic
// color from config.AccountColorPalette is chosen by account index (or FNV-1a hash of ID).
func (a *App) accountColorHex(accountID string) string {
	palette := config.AccountColorPalette
	if len(palette) == 0 {
		return "#7aa2f7"
	}
	if accountID == "" {
		return palette[0]
	}

	// Explicit color preference: config is authoritative for direct accounts; fall back to
	// loaded backend.Account / direct.accounts lists for test stubs or pre-config states.
	foundInCfg := false
	for _, acc := range a.cfg.Direct.Accounts {
		if acc.ID == accountID {
			foundInCfg = true
			if c := config.NormalizeHexColor(acc.Color); c != "" {
				return c
			}
			break
		}
	}
	if !foundInCfg {
		for _, acc := range a.accounts {
			if acc.ID == accountID {
				if c := config.NormalizeHexColor(acc.Color); c != "" {
					return c
				}
				break
			}
		}
		for _, acc := range a.direct.accounts {
			if acc.AccountID == accountID {
				if c := config.NormalizeHexColor(acc.Color); c != "" {
					return c
				}
				break
			}
		}
	}

	// Deterministic fallback by account index so distinct accounts get distinct palette colors.
	for i, acc := range a.accounts {
		if acc.ID == accountID {
			return palette[i%len(palette)]
		}
	}
	for i, acc := range a.cfg.Direct.Accounts {
		if acc.ID == accountID {
			return palette[i%len(palette)]
		}
	}
	for i, acc := range a.direct.accounts {
		if acc.AccountID == accountID {
			return palette[i%len(palette)]
		}
	}

	h := fnv.New32a()
	_, _ = h.Write([]byte(strings.ToLower(strings.TrimSpace(accountID))))
	return palette[int(h.Sum32())%len(palette)]
}

// accountColor returns the resolved mygo style.Color for accountID (UI thread).
func (a *App) accountColor(accountID string) style.Color {
	return hexColor(a.accountColorHex(accountID), style.Palette.Accent)
}

// isQuietAccount reports whether accountID has Quiet Inbox enabled (UI thread):
// notifications are suppressed and its unread mails are excluded from the tray/dock badge.
func (a *App) isQuietAccount(accountID string) bool {
	if accountID == "" {
		return false
	}
	for _, acc := range a.cfg.Direct.Accounts {
		if acc.ID == accountID {
			return acc.Quiet
		}
	}
	for _, acc := range a.accounts {
		if acc.ID == accountID {
			return acc.Quiet
		}
	}
	for _, acc := range a.direct.accounts {
		if acc.AccountID == accountID {
			return acc.Quiet
		}
	}
	return false
}

// isUnifiedMultiAccountView reports whether the active mail list spans multiple accounts,
// so per-account color bars/dots help distinguish rows without cluttering single-account views.
func (a *App) isUnifiedMultiAccountView() bool {
	if len(a.accounts) <= 1 {
		return false
	}
	if a.searchActive() {
		return a.effectiveSearchScope() == searchEverywhere
	}
	return a.selectedAccount == "" && !strings.HasPrefix(a.navID, "folder:")
}
