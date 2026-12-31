// Package androidmailto registers MailCove for email links (mailto:) on Android. It has no Go API:
// importing it makes the build take the activity in android/ and its intent filters
// (mygo-plugin.json) into the app. The activity hands the link to the app, which receives it like any
// other link (mygo.App.OnOpenURL).
package androidmailto
