package setup

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/slashdevops/secret"
)

// TestConfigureRedactionKeepsKeyMetadata pins what ConfigureRedaction is for:
// with a service-account key registered, its secret fields are redacted and
// its identifiers are not.
func TestConfigureRedactionKeepsKeyMetadata(t *testing.T) {
	const (
		projectID = "acme-identity-sync-prod"
		clientID  = "112233445566778899001"
		keyID     = "8f14e45fceea167a5a36dedd4bea2543b2c5f8a1"
		keyLine   = "MIIEvQIBADANBgkqhkiG9w0BAQEFAASCBKcwggSjAgEAAoIBAQC7"
	)

	key, err := json.Marshal(map[string]string{
		"type":           "service_account",
		"project_id":     projectID,
		"private_key_id": keyID,
		"private_key":    "-----BEGIN PRIVATE KEY-----\n" + keyLine + "\n-----END PRIVATE KEY-----\n",
		"client_email":   "sync@" + projectID + ".iam.gserviceaccount.com",
		"client_id":      clientID,
	})
	if err != nil {
		t.Fatalf("marshal key: %v", err)
	}

	ConfigureRedaction()
	secret.Register(string(key))

	for _, line := range []string{
		"group gcp-" + projectID + "-admins@example.com synced",
		"client_id=" + clientID,
	} {
		if got := secret.Scrub(line); got != line {
			t.Errorf("non-secret key metadata was redacted: %q", got)
		}
	}

	for _, part := range []string{keyID, keyLine} {
		if got := secret.Scrub("x " + part + " y"); strings.Contains(got, part) {
			t.Errorf("a secret field of the key survived: %q", got)
		}
	}
}
