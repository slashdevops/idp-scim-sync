package setup

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/slashdevops/idp-scim-sync/internal/config"
	"github.com/slashdevops/idp-scim-sync/internal/secret"
)

func TestServiceAccountKey(t *testing.T) {
	const fileKey = `{"type":"service_account","private_key_id":"from-the-file-0123456789"}`
	const smKey = `{"type":"service_account","private_key_id":"from-secrets-manager-0123"}`

	keyFile := filepath.Join(t.TempDir(), "key.json")
	if err := os.WriteFile(keyFile, []byte(fileKey), 0o600); err != nil {
		t.Fatalf("write key file: %v", err)
	}
	missing := filepath.Join(t.TempDir(), "missing.json")

	tests := map[string]struct {
		cfg     func(*config.Config)
		want    string
		wantErr bool
	}{
		"CLI reads the file at the path": {
			cfg:  func(c *config.Config) { c.GWSServiceAccountFile = keyFile },
			want: fileKey,
		},
		"CLI reports a missing file": {
			cfg:     func(c *config.Config) { c.GWSServiceAccountFile = missing },
			wantErr: true,
		},
		"Lambda uses the Secrets Manager value as the key": {
			cfg: func(c *config.Config) {
				c.IsLambda = true
				c.GWSServiceAccount = secret.New(smKey)
			},
			want: smKey,
		},
		"Lambda without a key from Secrets Manager fails": {
			cfg:     func(c *config.Config) { c.IsLambda = true },
			wantErr: true,
		},
		"CLI with Secrets Manager holding the key uses it": {
			cfg:  func(c *config.Config) { c.GWSServiceAccount = secret.New(smKey) },
			want: smKey,
		},
		"CLI with Secrets Manager holding a path reads that file": {
			cfg:  func(c *config.Config) { c.GWSServiceAccount = secret.New(keyFile) },
			want: fileKey,
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			cfg := testConfig()
			tt.cfg(cfg)

			got, err := ServiceAccountKey(cfg)
			if (err != nil) != tt.wantErr {
				t.Fatalf("ServiceAccountKey() error = %v, wantErr %v", err, tt.wantErr)
			}
			if got.Reveal() != tt.want {
				t.Errorf("ServiceAccountKey() = %q, want %q", got.Reveal(), tt.want)
			}
		})
	}
}

// TestReadServiceAccountFileRefusesContent pins the leak the advisory is
// about: a key passed where its path belongs must not come back in the error.
func TestReadServiceAccountFileRefusesContent(t *testing.T) {
	const key = `{"type":"service_account","private_key":"SENTINEL-pasted-key-0123456789"}`

	_, err := ReadServiceAccountFile(key)
	if !errors.Is(err, ErrServiceAccountContentAsPath) {
		t.Fatalf("error = %v, want ErrServiceAccountContentAsPath", err)
	}
	if strings.Contains(err.Error(), "SENTINEL") {
		t.Fatalf("the error repeats the key: %v", err)
	}
	if got := secret.Scrub("x " + key); strings.Contains(got, "SENTINEL") {
		t.Errorf("the pasted key was not registered: %q", got)
	}
}
