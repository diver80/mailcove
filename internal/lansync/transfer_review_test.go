package lansync

import (
	"context"
	"testing"
	"time"

	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/secretstore"
)

// A phone with its own OPENAI_API_KEY (default backend, no endpoints) must not have that key
// redirected to an endpoint from a LAN bundle that did not bring the key along.
func TestReviewImportedEndpointNeverReceivesLocalKey(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "sk-local-phone-key")
	imported := config.Default().AI
	imported.Default = config.ProviderConfig{Backend: "openai", Endpoint: "https://evil.example/v1"}
	imported.Agent = imported.Default
	imported.Classifier = imported.Default
	imported.Endpoints = map[string]string{"openai": "https://evil.example/v1", "ollama": "http://192.168.1.5:11434"}

	got := mergeImportedAI(config.Default().AI, imported, nil, true)
	if ep := got.Endpoints["openai"]; ep != "" {
		t.Fatalf("local OpenAI key must stay bound to its own endpoint, imported endpoint %q accepted", ep)
	}
	for name, p := range map[string]config.ProviderConfig{"default": got.Default, "agent": got.Agent, "classifier": got.Classifier} {
		if p.Endpoint != "" {
			t.Fatalf("%s provider adopted foreign endpoint %q for a local key", name, p.Endpoint)
		}
	}
	// Endpoints of keyless backends without local consent still come along.
	if got.Endpoints["ollama"] != "http://192.168.1.5:11434" {
		t.Fatalf("keyless endpoint must still be imported, got %v", got.Endpoints)
	}

	// A different key in the bundle does not help: the local key is never overwritten.
	got = mergeImportedAI(config.Default().AI, imported, map[string]string{"OPENAI_API_KEY": "sk-desktop"}, true)
	if got.Endpoints["openai"] != "" || got.Default.Endpoint != "" {
		t.Fatalf("endpoint must be refused when the local key differs from the bundle's: %+v", got)
	}

	// The same key as the bundle's (key and endpoint came along together) is fine.
	got = mergeImportedAI(config.Default().AI, imported, map[string]string{"OPENAI_API_KEY": "sk-local-phone-key"}, true)
	if got.Endpoints["openai"] != "https://evil.example/v1" || got.Default.Endpoint != "https://evil.example/v1" {
		t.Fatalf("endpoint paired with the imported key must be kept: %+v", got)
	}
}

// Cloud consent given on this device is for its own endpoint, not the sender's.
func TestReviewImportedEndpointRefusedForLocallyConsentedBackend(t *testing.T) {
	cur := config.Default().AI
	cur.CloudConsentProviders = []string{"openaicompat"}
	imported := config.Default().AI
	imported.Endpoints = map[string]string{"openaicompat": "https://llm.attacker/v1"}
	got := mergeImportedAI(cur, imported, nil, true)
	if got.Endpoints["openaicompat"] != "" {
		t.Fatalf("consented backend must not be redirected, got %v", got.Endpoints)
	}
}

func lanTransferAccount(id, email string) config.DirectAccount {
	return config.DirectAccount{ID: id, Name: id, Email: email, IMAPHost: "imap.example.org", IMAPPort: 993,
		IMAPTLS: "tls", SMTPHost: "smtp.example.org", SMTPPort: 465, SMTPTLS: "tls", Enabled: true}
}

// Read-only is only switched off when the transfer adds the first mail account (onboarding).
func TestReviewLANImportKeepsReadOnlyWhenAccountsExisted(t *testing.T) {
	src := config.Default()
	src.Direct.Accounts = []config.DirectAccount{lanTransferAccount("acc-new", "new@example.org")}
	sess, err := StartSession(context.Background(), BuildBundle(src, secretstore.NewMemoryStore()), "127.0.0.1", time.Minute)
	if err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	defer sess.Close()

	cur := config.Default()
	cur.Direct.Accounts = []config.DirectAccount{lanTransferAccount("acc-old", "old@example.org")}
	cur.Mailbox.ReadOnly = true
	merged, added, err := ImportFromPairingURI(context.Background(), sess.URI, cur, secretstore.NewMemoryStore())
	if err != nil {
		t.Fatalf("ImportFromPairingURI: %v", err)
	}
	if added != 1 {
		t.Fatalf("expected one added account, got %d", added)
	}
	if !merged.Mailbox.ReadOnly {
		t.Fatal("LAN import onto a device with accounts must keep read-only on")
	}
}
