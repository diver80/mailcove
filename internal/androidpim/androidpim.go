package androidpim

import (
	"context"
	"errors"
	"time"
)

const pluginID = "androidpim"

var (
	ErrUnsupported      = errors.New("android device contacts/calendars are only available on Android")
	ErrPermissionDenied = errors.New("android permission denied")
)

// PermissionStatus reports which Android PIM permissions are currently granted.
type PermissionStatus struct {
	Contacts  bool `json:"contacts"`
	Calendars bool `json:"calendars"`
}

// Calendar is a visible calendar from Android's CalendarContract.
type Calendar struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	AccountName string `json:"accountName"`
	Color       string `json:"color"`
}

// Event is an expanded event instance from Android's CalendarContract.Instances.
type Event struct {
	EventID      string `json:"eventId"`
	CalendarID   string `json:"calendarId"`
	Title        string `json:"title"`
	StartMs      int64  `json:"startMs"`
	EndMs        int64  `json:"endMs"`
	AllDay       bool   `json:"allDay"`
	Location     string `json:"location"`
	Description  string `json:"description"`
	Timezone     string `json:"timezone"`
	Status       string `json:"status"`
	SelfResponse string `json:"selfResponse"`
	Recurring    bool   `json:"recurring"`
	Organizer    string `json:"organizer"`
}

// CalendarSnapshot holds the calendars and expanded event instances returned by Android.
type CalendarSnapshot struct {
	Calendars []Calendar `json:"calendars"`
	Events    []Event    `json:"events"`
}

// Contact is a read-only contact from Android's ContactsContract.
type Contact struct {
	ID          string `json:"id"`
	DisplayName string `json:"displayName"`
	FirstName   string `json:"firstName"`
	LastName    string `json:"lastName"`
	Email       string `json:"email"`
	SecondEmail string `json:"secondEmail"`
	Phone       string `json:"phone"`
	Mobile      string `json:"mobile"`
	Company     string `json:"company"`
	JobTitle    string `json:"jobTitle"`
	Website     string `json:"website"`
	Address     string `json:"address"`
	Notes       string `json:"notes"`
}

// Provider abstracts the Android PIM native bridge for production and unit tests.
type Provider interface {
	Supported() bool
	Status(ctx context.Context) (PermissionStatus, error)
	RequestPermissions(ctx context.Context, contacts, calendars bool) (PermissionStatus, error)
	ListCalendarsAndEvents(ctx context.Context, start, end time.Time) (CalendarSnapshot, error)
	ListContacts(ctx context.Context) ([]Contact, error)
	// OpenSettings shows the app's page in Android's settings. After a repeated denial Android no longer
	// asks, and the permission can only be given there.
	OpenSettings(ctx context.Context) error
}
