package mailengine

import (
	"context"
	"strings"
	"testing"

	"github.com/diver80/mailcove/internal/backend"
)

// TestCardDAVContactWritesBlockedInReadOnly: saving or deleting a CardDAV contact must not
// change anything (locally or remotely) while the mailbox is read-only.
func TestCardDAVContactWritesBlockedInReadOnly(t *testing.T) {
	eng, _ := newReadOnlyReviewEngine(t, true)
	ctx := context.Background()

	_, err := eng.SaveContact(ctx, backend.ContactRecord{AddressBookID: "carddav:book-1", DisplayName: "Eve", Email: "eve@example.org"})
	if err == nil || !strings.HasPrefix(err.Error(), "read_only:") {
		t.Fatalf("SaveContact(carddav) in read-only: want read_only error, got %v", err)
	}

	// Seed a CardDAV contact directly, then try to delete it.
	seeded, err := eng.store.SaveContactFull(ctx, backend.ContactRecord{AddressBookID: "carddav:book-1", DisplayName: "Bob", Email: "bob@example.org"})
	if err != nil {
		t.Fatal(err)
	}
	if err := eng.DeleteContact(ctx, seeded.ID); err == nil || !strings.HasPrefix(err.Error(), "read_only:") {
		t.Fatalf("DeleteContact(carddav) in read-only: want read_only error, got %v", err)
	}
	if _, err := eng.store.GetContact(ctx, seeded.ID); err != nil {
		t.Fatalf("contact was deleted locally in read-only mode: %v", err)
	}

	// Local address book stays editable.
	if _, err := eng.SaveContact(ctx, backend.ContactRecord{AddressBookID: LocalAddressBookID, DisplayName: "Local", Email: "l@example.org"}); err != nil {
		t.Fatalf("local contact save in read-only: %v", err)
	}
}
