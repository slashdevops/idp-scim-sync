package google

import (
	"bytes"
	"fmt"
	"log/slog"
	"strings"
	"testing"
)

// TestDirectoryServiceConfigNeverPrintsTheKey pins that the config holding the
// service-account key can be printed or logged in any form without it.
func TestDirectoryServiceConfigNeverPrintsTheKey(t *testing.T) {
	const key = `{"type":"service_account","private_key":"SENTINEL-google-key-0123456789"}`

	cfg := DirectoryServiceConfig{
		UserEmail:      "admin@example.com",
		UserAgent:      "idp-scim-sync/test",
		ServiceAccount: []byte(key),
		Scopes:         []string{"scope"},
	}

	var out bytes.Buffer
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%d"} {
		fmt.Fprintf(&out, verb+"\n", cfg)
		fmt.Fprintf(&out, verb+"\n", &cfg)
	}
	slog.New(slog.NewJSONHandler(&out, nil)).Info("cfg", "cfg", cfg)
	slog.New(slog.NewTextHandler(&out, nil)).Info("cfg", "cfg", &cfg)

	for _, leak := range []string{"SENTINEL", fmt.Sprintf("%x", "SENTINEL")} {
		if strings.Contains(out.String(), leak) {
			t.Fatalf("the config printed its key:\n%s", out.String())
		}
	}
	if !strings.Contains(out.String(), "admin@example.com") {
		t.Errorf("the printed config lost its non-secret fields:\n%s", out.String())
	}
}
