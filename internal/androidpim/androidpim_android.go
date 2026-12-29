//go:build android

package androidpim

import (
	"context"
	"errors"
	"time"

	"github.com/egoist/mygo"
)

type androidProvider struct{}

// Default returns the platform's Android PIM provider.
func Default() Provider { return androidProvider{} }

func (androidProvider) Supported() bool { return true }

func (androidProvider) Status(ctx context.Context) (PermissionStatus, error) {
	var res PermissionStatus
	err := mygo.Native(pluginID).Call(ctx, "status", nil, &res)
	return res, mapNativeErr(err)
}

func (androidProvider) RequestPermissions(ctx context.Context, contacts, calendars bool) (PermissionStatus, error) {
	var res PermissionStatus
	err := mygo.Native(pluginID).Call(ctx, "requestPermissions", map[string]any{
		"contacts":  contacts,
		"calendars": calendars,
	}, &res)
	return res, mapNativeErr(err)
}

func (androidProvider) ListCalendarsAndEvents(ctx context.Context, start, end time.Time) (CalendarSnapshot, error) {
	var res CalendarSnapshot
	err := mygo.Native(pluginID).Call(ctx, "listCalendarsAndEvents", map[string]any{
		"startMs": start.UnixMilli(),
		"endMs":   end.UnixMilli(),
	}, &res)
	return res, mapNativeErr(err)
}

func (androidProvider) ListContacts(ctx context.Context) ([]Contact, error) {
	var res struct {
		Contacts []Contact `json:"contacts"`
	}
	err := mygo.Native(pluginID).Call(ctx, "listContacts", nil, &res)
	return res.Contacts, mapNativeErr(err)
}

func (androidProvider) OpenSettings(ctx context.Context) error {
	return mapNativeErr(mygo.Native(pluginID).Call(ctx, "openSettings", nil, nil))
}

func mapNativeErr(err error) error {
	if err == nil {
		return nil
	}
	var ne *mygo.NativeError
	if errors.As(err, &ne) && ne.Code == "PermissionDenied" {
		return ErrPermissionDenied
	}
	return err
}
