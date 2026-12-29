//go:build !android

package androidpim

import (
	"context"
	"time"
)

type noopProvider struct{}

// Default returns the platform's Android PIM provider (unsupported on non-Android).
func Default() Provider { return noopProvider{} }

func (noopProvider) Supported() bool { return false }

func (noopProvider) Status(context.Context) (PermissionStatus, error) {
	return PermissionStatus{}, ErrUnsupported
}

func (noopProvider) RequestPermissions(context.Context, bool, bool) (PermissionStatus, error) {
	return PermissionStatus{}, ErrUnsupported
}

func (noopProvider) ListCalendarsAndEvents(context.Context, time.Time, time.Time) (CalendarSnapshot, error) {
	return CalendarSnapshot{}, ErrUnsupported
}

func (noopProvider) ListContacts(context.Context) ([]Contact, error) {
	return nil, ErrUnsupported
}

func (noopProvider) OpenSettings(context.Context) error { return ErrUnsupported }
