//go:build android

package nativeui

import (
	"context"

	"github.com/egoist/mygo/plugins/permissionflow"
)

func classifyAndroidNotifyPermission(st permissionflow.Status) sysNotifyStatus {
	switch st {
	case permissionflow.Granted:
		return sysNotifyGranted
	case permissionflow.Denied:
		return sysNotifyDenied
	case permissionflow.NotDetermined:
		return sysNotifyNotAsked
	default:
		return sysNotifyUnknown
	}
}

// androidNotifyStatus checks POST_NOTIFICATIONS (Android 13+) and system notification state
// via mygo's permissionflow plugin without prompting the user.
func androidNotifyStatus() sysNotifyStatus {
	st, err := permissionflow.Check(permissionflow.Notifications)
	if err != nil {
		return sysNotifyUnknown
	}
	return classifyAndroidNotifyPermission(st)
}

// requestAndroidNotifyPermission triggers Android's runtime POST_NOTIFICATIONS dialog
// (must be called off the UI thread).
func requestAndroidNotifyPermission(ctx context.Context) sysNotifyStatus {
	st, err := permissionflow.Request(ctx, permissionflow.Notifications)
	if err != nil {
		return androidNotifyStatus()
	}
	return classifyAndroidNotifyPermission(st)
}

// openAndroidNotifySettings opens MailCove's Android app settings page so the user can re-enable
// notifications after denying the runtime prompt.
func openAndroidNotifySettings(_ bool) {
	_ = permissionflow.OpenSettings(permissionflow.Notifications)
}
