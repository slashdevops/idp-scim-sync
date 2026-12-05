package config

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/spf13/viper"

	"github.com/slashdevops/idp-scim-sync/internal/secret"
)

// credentialName matches field names that suggest a credential.
var credentialName = regexp.MustCompile(`(?i)token|secret|password|credential|key|serviceaccount`)

// notCredentials are fields whose names match credentialName but which hold
// no credential. Adding a field here is a statement, made in review, that it
// is safe to print.
var notCredentials = map[string]string{
	"GWSServiceAccountFile":           "a file path",
	"GWSServiceAccountFileSecretName": "the name of a secret, not its value",
	"GWSUserEmailSecretName":          "the name of a secret, not its value",
	"AWSSCIMEndpointSecretName":       "the name of a secret, not its value",
	"AWSSCIMAccessTokenSecretName":    "the name of a secret, not its value",
	"AWSS3BucketKey":                  "an S3 object key",
	"GWSServiceAccountScopes":         "OAuth scope URLs",
	"UseSecretsManager":               "a switch",
}

// TestCredentialFieldsAreSecretStrings fails when a credential is added to
// Config as a plain string, which would make it printable.
func TestCredentialFieldsAreSecretStrings(t *testing.T) {
	secretType := reflect.TypeFor[secret.String]()

	for field := range reflect.TypeFor[Config]().Fields() {
		if !credentialName.MatchString(field.Name) {
			continue
		}
		if _, ok := notCredentials[field.Name]; ok {
			continue
		}

		if field.Type != secretType {
			t.Errorf("Config.%s looks like a credential but is %s, not secret.String; make it a secret.String, or add it to notCredentials with the reason it is safe to print",
				field.Name, field.Type)
		}
	}

	for name := range notCredentials {
		if _, ok := reflect.TypeFor[Config]().FieldByName(name); !ok {
			t.Errorf("notCredentials lists %s, which is no longer a Config field", name)
		}
	}
}

func TestLogValueOmitsCredentials(t *testing.T) {
	const token = "SENTINEL-config-token-0123456789"
	const key = `{"type":"service_account","private_key":"SENTINEL-config-key-0123456789"}`

	cfg := New()
	cfg.AWSSCIMAccessToken = secret.New(token)
	cfg.GWSServiceAccount = secret.New(key)

	var out bytes.Buffer
	for _, h := range []slog.Handler{
		slog.NewTextHandler(&out, nil),
		slog.NewJSONHandler(&out, nil),
	} {
		slog.New(h).Info("app config", "config", cfg, "pointer", &cfg)
	}

	for _, credential := range []string{token, "SENTINEL-config-key"} {
		if strings.Contains(out.String(), credential) {
			t.Fatalf("the logged config holds a credential:\n%s", out.String())
		}
	}

	for _, want := range []string{"aws_scim_access_token_set", "gws_service_account_set"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the logged config has no %q field:\n%s", want, out.String())
		}
	}
}

func TestViperDecodesTheTokenFromEnvAndFile(t *testing.T) {
	const fromEnv = "SENTINEL-token-from-env-012345"
	const fromFile = "SENTINEL-token-from-file-012345"

	t.Run("env", func(t *testing.T) {
		t.Setenv("IDPSCIM_AWS_SCIM_ACCESS_TOKEN", fromEnv)

		v := viper.New()
		v.SetEnvPrefix("idpscim")
		if err := v.BindEnv("aws_scim_access_token"); err != nil {
			t.Fatalf("BindEnv: %v", err)
		}

		var cfg Config
		if err := v.Unmarshal(&cfg, viper.DecodeHook(DecodeHook())); err != nil {
			t.Fatalf("Unmarshal: %v", err)
		}

		if got := cfg.AWSSCIMAccessToken.Reveal(); got != fromEnv {
			t.Errorf("token = %q, want %q", got, fromEnv)
		}
	})

	t.Run("file", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "idpscim.yaml")
		if err := os.WriteFile(path, []byte("aws_scim_access_token: "+fromFile+"\ngws_groups_filter: a,b\n"), 0o600); err != nil {
			t.Fatalf("write config: %v", err)
		}

		v := viper.New()
		v.SetConfigFile(path)
		if err := v.ReadInConfig(); err != nil {
			t.Fatalf("ReadInConfig: %v", err)
		}

		var cfg Config
		if err := v.Unmarshal(&cfg, viper.DecodeHook(DecodeHook())); err != nil {
			t.Fatalf("Unmarshal: %v", err)
		}

		if got := cfg.AWSSCIMAccessToken.Reveal(); got != fromFile {
			t.Errorf("token = %q, want %q", got, fromFile)
		}
		// The default hooks must survive the composition.
		if got := cfg.GWSGroupsFilter; len(got) != 2 {
			t.Errorf("gws_groups_filter = %q, want two entries split on the comma", got)
		}
	})

	t.Run("without the hook the token is rejected, not silently dropped", func(t *testing.T) {
		v := viper.New()
		v.Set("aws_scim_access_token", fromFile)

		var cfg Config
		if err := v.Unmarshal(&cfg); err == nil {
			t.Error("Unmarshal without DecodeHook succeeded; it must fail loudly")
		}
	})
}

func TestLooksLikeServiceAccountJSON(t *testing.T) {
	tests := map[string]bool{
		"credentials.json":                 false,
		"/etc/idpscim/key.json":            false,
		`{"type":"service_account"}`:       true,
		"  \n{\n  \"type\": \"x\"\n}":      true,
		"":                                 false,
		`C:\keys\service-account {1}.json`: false,
	}

	for in, want := range tests {
		if got := LooksLikeServiceAccountJSON(in); got != want {
			t.Errorf("LooksLikeServiceAccountJSON(%q) = %v, want %v", in, got, want)
		}
	}
}
