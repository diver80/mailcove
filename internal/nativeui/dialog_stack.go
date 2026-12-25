package nativeui

import "slices"

// The dialogs of the main window. a.modal tracks each one by its open flag, so that shortcuts
// stay off behind every dialog without a list that has to be kept up to date. Functions that
// return before they reach a.modal call trackDialog first (TestDialogsAreTracked checks it):
// then a dialog counts as open as soon as its flag is set, not only once it was drawn.

// trackDialog makes the dialog that open belongs to count in modalOpen (UI thread).
func (a *App) trackDialog(open *bool) {
	if open != nil && !slices.Contains(a.dialogs, open) {
		a.dialogs = append(a.dialogs, open)
	}
}

// untrackDialog takes it back, for what shows in a window of its own instead (UI thread).
func (a *App) untrackDialog(open *bool) {
	if i := slices.Index(a.dialogs, open); i >= 0 {
		a.dialogs = slices.Delete(a.dialogs, i, i+1)
	}
}

// modalOpen reports whether a dialog or the Command Palette is over the main window (UI thread).
func (a *App) modalOpen() bool {
	return a.cmdPaletteOpen() || slices.ContainsFunc(a.dialogs, func(open *bool) bool { return *open })
}
