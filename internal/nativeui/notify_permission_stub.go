//go:build !android

package nativeui

import "context"

func androidNotifyStatus() sysNotifyStatus { return sysNotifyUnknown }

func requestAndroidNotifyPermission(context.Context) sysNotifyStatus { return sysNotifyUnknown }

func openAndroidNotifySettings(bool) {}
