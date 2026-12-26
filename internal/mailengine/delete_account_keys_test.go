package mailengine

import (
	"context"
	"testing"

	"github.com/diver80/mailcove/internal/config"
)

// Removing an account leaves none of its credentials behind, and those of the others alone.
func TestDeleteAccountRemovesItsCredentials(t *testing.T) {
	ctx := context.Background()
	eng, _ := newAccountSettingsEngine(t)
	keys := func(id string) []string {
		return []string{eng.accountSecretKey(id), mailOAuthTokenKey(id), mailOAuthSecretKey(id)}
	}
	var ids []string
	for _, email := range []string{"gone@example.org", "stays@example.org"} {
		acc, err := eng.SaveAccount(ctx, config.DirectAccount{Email: email, IMAPHost: "imap.example.org"}, "pw")
		if err != nil {
			t.Fatal(err)
		}
		for _, k := range keys(acc.ID) {
			if err := eng.secrets.Set(k, "x"); err != nil {
				t.Fatal(err)
			}
		}
		ids = append(ids, acc.ID)
	}
	if err := eng.DeleteAccount(ctx, ids[0]); err != nil {
		t.Fatal(err)
	}
	for i, id := range ids {
		for _, k := range keys(id) {
			if v, _ := eng.secrets.Get(k); (v != "") != (i == 1) {
				t.Errorf("account %d: a credential was kept or lost: %v", i, v != "")
			}
		}
	}
	// A sign-in or token refresh that ends only now leaves nothing behind.
	if eng.storeOAuthToken(ids[0], "late") || !eng.storeOAuthToken(ids[1], "new") {
		t.Error("stored for the removed account, or not for the other")
	}
	if v, _ := eng.secrets.Get(mailOAuthTokenKey(ids[0])); v != "" {
		t.Error("the token came back")
	}
}
