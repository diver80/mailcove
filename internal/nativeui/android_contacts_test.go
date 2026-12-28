package nativeui

import (
	"errors"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/ai"
	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/mailengine"
)

// Found contact details never go into a read-only contact of the Android device.
func TestContactProposalsLeaveDeviceContactsAlone(t *testing.T) {
	found := []ai.ExtractedContact{{DisplayName: "Ada Lovelace", Email: "ada@example.org", Phone: "+4999"}}
	device := backend.ContactRecord{ID: "android-contact-1", AddressBookID: mailengine.AndroidAddressBookID, DisplayName: "Ada Lovelace", Email: "ada@example.org"}
	local := backend.ContactRecord{ID: "c1", AddressBookID: mailengine.LocalAddressBookID, DisplayName: "Ada Lovelace", Email: "ada@example.org"}

	if p := buildContactProposalsLang(found, []backend.ContactRecord{device}, "en")[0]; p.Status != "new" || p.Existing != nil {
		t.Fatalf("only on the device: %+v", p)
	}
	for _, list := range [][]backend.ContactRecord{{device, local}, {local, device}} {
		if p := buildContactProposalsLang(found, list, "en")[0]; p.Status != "enrich" || p.Existing == nil || p.Existing.ID != "c1" {
			t.Fatalf("local contact not preferred: %+v", p)
		}
	}
	nameOnly := local
	nameOnly.Email = ""
	if p := buildContactProposalsLang(found, []backend.ContactRecord{device, nameOnly}, "en")[0]; p.Status != "enrich" || p.Existing == nil || p.Existing.ID != "c1" {
		t.Fatalf("device contact hides the local one: %+v", p)
	}
	if g := duplicateContactGroups([]backend.ContactRecord{device, device}); len(g) != 0 {
		t.Fatalf("offers to merge device contacts: %+v", g)
	}
}

func TestDeviceContactIsShownReadOnly(t *testing.T) {
	cfg := config.Default()
	cfg.Language = "en"
	app := NewApp(Options{ConfigLoader: func() (config.Config, error) { return cfg, nil }})
	show := func(book string) *ui.Tester {
		app.selectContact(backend.ContactRecord{ID: "x", AddressBookID: book, DisplayName: "Ada Lovelace", Email: "ada@example.org", Phone: "+4999"})
		tt := ui.NewTester(app.renderContactForm, 700, 900)
		tt.Frame()
		return tt
	}
	if tt := show(mailengine.LocalAddressBookID); !tt.HasText("Save Contact") {
		t.Fatalf("local contact: %q", tt.Texts())
	}
	tt := show(mailengine.AndroidAddressBookID)
	if tt.HasText("Save Contact") || tt.HasText("Complete with AI") || !tt.HasText("+4999") {
		t.Fatalf("device contact: %q", tt.Texts())
	}
}

func TestDeviceContactErrorIsTranslated(t *testing.T) {
	err := errors.New("device_contact_read_only: contacts of the Android device are read-only")
	for lang, want := range map[string]string{"de": "Kontakte-App des Handys", "en": "phone's contacts app"} {
		if got := localizeError(err, lang); !strings.Contains(got, want) || strings.Contains(got, "device_contact") {
			t.Errorf("%s: %q", lang, got)
		}
	}
}
