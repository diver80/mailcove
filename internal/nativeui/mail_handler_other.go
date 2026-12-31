//go:build android || ios || !(darwin || linux || windows)

package nativeui

// Phones have no default mail app that an app could set: Android asks the user with the first link.
func systemMailHandler() mailHandler { return mailHandler{} }
