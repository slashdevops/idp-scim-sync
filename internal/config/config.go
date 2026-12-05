// Package config provides the configuration for the application.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/go-viper/mapstructure/v2"

	"github.com/slashdevops/idp-scim-sync/internal/model"
	"github.com/slashdevops/idp-scim-sync/internal/secret"
)

const (
	// DefaultIsLambda is the program execute as a lambda function?
	DefaultIsLambda = false

	// DefaultLogLevel is the default logging level.
	// possible values: "debug", "info", "warn", "error", "fatal", "panic"
	DefaultLogLevel = "info"

	// DefaultLogFormat is the default format of the logger
	// possible values: "text", "json"
	DefaultLogFormat = "text"

	// DefaultDebug is the default debug status.
	DefaultDebug = false

	// DefaultGWSServiceAccountFile is the name of the file containing the service account credentials.
	DefaultGWSServiceAccountFile = "credentials.json"

	// DefaultSyncMethod is the default sync method to use.
	DefaultSyncMethod = "groups"

	// DefaultAWSS3BucketKey is the key of the AWS S3 bucket.
	DefaultAWSS3BucketKey = "state.json"

	// DefaultConfigFile is the default config file name.
	DefaultConfigFile = ".idpscim.yaml"

	// DefaultGWSServiceAccountFileSecretName is the name of the secret containing the service account credentials.
	DefaultGWSServiceAccountFileSecretName = "IDPSCIM_GWSServiceAccountFile"

	// DefaultGWSUserEmailSecretName is the name of the secret containing the user email.
	DefaultGWSUserEmailSecretName = "IDPSCIM_GWSUserEmail"

	// DefaultAWSSCIMEndpointSecretName is the name of the secret containing the SCIM endpoint.
	DefaultAWSSCIMEndpointSecretName = "IDPSCIM_SCIMEndpoint"

	// DefaultAWSSCIMAccessTokenSecretName is the name of the secret containing the SCIM access token.
	DefaultAWSSCIMAccessTokenSecretName = "IDPSCIM_SCIMAccessToken"

	// DefaultUseSecretsManager determines if we will use the AWS Secrets Manager secrets or program parameter values
	DefaultUseSecretsManager = false
)

var (
	// ErrInvalidLogLevel is returned when the log level is invalid.
	ErrInvalidLogLevel = errors.New("invalid log level")
	// ErrInvalidLogFormat is returned when the log format is invalid.
	ErrInvalidLogFormat = errors.New("invalid log format")
	// ErrMissingAWSSCIMEndpoint is returned when the AWS SCIM endpoint is missing.
	ErrMissingAWSSCIMEndpoint = errors.New("missing AWS SCIM endpoint")
	// ErrMissingAWSSCIMAccessToken is returned when the AWS SCIM access token is missing.
	ErrMissingAWSSCIMAccessToken = errors.New("missing AWS SCIM access token")
	// ErrMissingGWSServiceAccountFile is returned when the GWS service account file is missing.
	ErrMissingGWSServiceAccountFile = errors.New("missing GWS service account file")
	// ErrMissingGWSUserEmail is returned when the GWS user email is missing.
	ErrMissingGWSUserEmail = errors.New("missing GWS user email")
)

// Config represents the configuration of the application.
type Config struct {
	// AWSSCIMAccessToken is the bearer token of the AWS SCIM API. It is a
	// secret.String, so it cannot be printed; viper fills it through
	// DecodeHook.
	AWSSCIMAccessToken secret.String `mapstructure:"aws_scim_access_token" json:"aws_scim_access_token" yaml:"aws_scim_access_token"`

	// GWSServiceAccount is the content of the Google Workspace service-account
	// key. It is never read from configuration: it is filled from AWS Secrets
	// Manager, or by reading GWSServiceAccountFile.
	GWSServiceAccount secret.String `mapstructure:"-" json:"-" yaml:"-"`

	ConfigFile string `mapstructure:"config-file"`

	LogLevel  string `mapstructure:"log_level" json:"log_level" yaml:"log_level"`
	LogFormat string `mapstructure:"log_format" json:"log_format" yaml:"log_format"`

	// GWSServiceAccountFile is the path of the Google Workspace service-account
	// key file. It is a path only, never the key itself; see GWSServiceAccount.
	GWSServiceAccountFile           string `mapstructure:"gws_service_account_file" json:"gws_service_account_file" yaml:"gws_service_account_file"`
	GWSUserEmail                    string `mapstructure:"gws_user_email" json:"gws_user_email" yaml:"gws_user_email"`
	GWSServiceAccountFileSecretName string `mapstructure:"gws_service_account_file_secret_name" json:"gws_service_account_file_secret_name" yaml:"gws_service_account_file_secret_name"`
	GWSUserEmailSecretName          string `mapstructure:"gws_user_email_secret_name" json:"gws_user_email_secret_name" yaml:"gws_user_email_secret_name"`

	AWSSCIMEndpoint              string `mapstructure:"aws_scim_endpoint" json:"aws_scim_endpoint" yaml:"aws_scim_endpoint"`
	AWSSCIMEndpointSecretName    string `mapstructure:"aws_scim_endpoint_secret_name" json:"aws_scim_endpoint_secret_name" yaml:"aws_scim_endpoint_secret_name"`
	AWSSCIMAccessTokenSecretName string `mapstructure:"aws_scim_access_token_secret_name" json:"aws_scim_access_token_secret_name" yaml:"aws_scim_access_token_secret_name"`

	AWSS3BucketName string `mapstructure:"aws_s3_bucket_name" json:"aws_s3_bucket_name" yaml:"aws_s3_bucket_name"`
	AWSS3BucketKey  string `mapstructure:"aws_s3_bucket_key" json:"aws_s3_bucket_key" yaml:"aws_s3_bucket_key"`

	// SyncMethod allow to defined the sync method used to get the user and groups from Google Workspace
	SyncMethod string `mapstructure:"sync_method" json:"sync_method" yaml:"sync_method"`

	GWSGroupsFilter         []string `mapstructure:"gws_groups_filter" json:"gws_groups_filter" yaml:"gws_groups_filter"`
	GWSUsersFilter          []string `mapstructure:"gws_users_filter" json:"gws_users_filter" yaml:"gws_users_filter"`
	GWSServiceAccountScopes []string `mapstructure:"gws_service_account_scopes" json:"gws_service_account_scopes" yaml:"gws_service_account_scopes"`

	// SyncUserFields controls which optional user attributes are synced from the identity provider.
	// When empty (default), all fields are synced. When specified, only listed fields are included.
	// Valid values: phoneNumbers, addresses, title, preferredLanguage, locale, timezone,
	// nickName, profileURL, userType, enterpriseData
	SyncUserFields []string `mapstructure:"sync_user_fields" json:"sync_user_fields" yaml:"sync_user_fields"`

	IsLambda bool
	Debug    bool

	// UseSecretsManager determines if we will use the AWS Secrets Manager secrets or program parameter values
	UseSecretsManager bool `mapstructure:"use_secrets_manager" json:"use_secrets_manager" yaml:"use_secrets_manager"`
}

// LogValue implements slog.LogValuer. It lists the fields that are safe to log
// by name, so a field added to Config later is not logged until someone adds
// it here, and it reports credentials only as set or not set.
func (c Config) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("config_file", c.ConfigFile),
		slog.String("log_level", c.LogLevel),
		slog.String("log_format", c.LogFormat),
		slog.Bool("is_lambda", c.IsLambda),
		slog.Bool("use_secrets_manager", c.UseSecretsManager),
		slog.String("sync_method", c.SyncMethod),
		slog.Any("sync_user_fields", c.SyncUserFields),
		slog.String("gws_user_email", c.GWSUserEmail),
		slog.Bool("gws_service_account_set", !c.GWSServiceAccount.IsZero()),
		slog.String("gws_service_account_file", c.GWSServiceAccountFile),
		slog.Any("gws_service_account_scopes", c.GWSServiceAccountScopes),
		slog.Any("gws_groups_filter", c.GWSGroupsFilter),
		slog.Any("gws_users_filter", c.GWSUsersFilter),
		slog.String("aws_scim_endpoint", c.AWSSCIMEndpoint),
		slog.Bool("aws_scim_access_token_set", !c.AWSSCIMAccessToken.IsZero()),
		slog.String("aws_s3_bucket_name", c.AWSS3BucketName),
		slog.String("aws_s3_bucket_key", c.AWSS3BucketKey),
		slog.String("gws_service_account_file_secret_name", c.GWSServiceAccountFileSecretName),
		slog.String("gws_user_email_secret_name", c.GWSUserEmailSecretName),
		slog.String("aws_scim_endpoint_secret_name", c.AWSSCIMEndpointSecretName),
		slog.String("aws_scim_access_token_secret_name", c.AWSSCIMAccessTokenSecretName),
	)
}

// DecodeHook returns the mapstructure decode hook to pass to viper.Unmarshal
// (as viper.DecodeHook(config.DecodeHook())). It keeps viper's two default
// hooks and adds TextUnmarshallerHookFunc, which is what fills the
// secret.String fields. Without it, viper.Unmarshal fails on those fields
// rather than leaving them empty.
func DecodeHook() mapstructure.DecodeHookFunc {
	return mapstructure.ComposeDecodeHookFunc(
		mapstructure.StringToTimeDurationHookFunc(),
		mapstructure.StringToSliceHookFunc(","),
		mapstructure.TextUnmarshallerHookFunc(),
	)
}

// LooksLikeServiceAccountJSON reports whether v is the content of a key file
// rather than a path to one: JSON content starts with "{" and no sensible path
// does. Callers use it to treat a value as a credential before anything can
// echo it, for example in a "cannot open <path>" error.
func LooksLikeServiceAccountJSON(v string) bool {
	return strings.HasPrefix(strings.TrimSpace(v), "{")
}

// New returns a new Config
func New() Config {
	return Config{
		ConfigFile:                      DefaultConfigFile,
		IsLambda:                        DefaultIsLambda,
		Debug:                           DefaultDebug,
		LogLevel:                        DefaultLogLevel,
		LogFormat:                       DefaultLogFormat,
		GWSServiceAccountFile:           DefaultGWSServiceAccountFile,
		SyncMethod:                      DefaultSyncMethod,
		AWSS3BucketKey:                  DefaultAWSS3BucketKey,
		GWSServiceAccountFileSecretName: DefaultGWSServiceAccountFileSecretName,
		GWSUserEmailSecretName:          DefaultGWSUserEmailSecretName,
		AWSSCIMEndpointSecretName:       DefaultAWSSCIMEndpointSecretName,
		AWSSCIMAccessTokenSecretName:    DefaultAWSSCIMAccessTokenSecretName,
		UseSecretsManager:               DefaultUseSecretsManager,
		GWSServiceAccountScopes: []string{
			"https://www.googleapis.com/auth/admin.directory.group.readonly",
			"https://www.googleapis.com/auth/admin.directory.group.member.readonly",
			"https://www.googleapis.com/auth/admin.directory.user.readonly",
		},
	}
}

// Validate validates the configuration.
func (c *Config) Validate() error {
	validLogLevels := map[string]bool{
		"debug": true, "info": true, "warn": true, "error": true, "fatal": true, "panic": true,
	}
	if !validLogLevels[c.LogLevel] {
		return ErrInvalidLogLevel
	}

	validLogFormats := map[string]bool{
		"text": true, "json": true,
	}
	if !validLogFormats[c.LogFormat] {
		return ErrInvalidLogFormat
	}

	if !c.UseSecretsManager {
		if c.AWSSCIMEndpoint == "" {
			return ErrMissingAWSSCIMEndpoint
		}
		if c.AWSSCIMAccessToken.IsZero() {
			return ErrMissingAWSSCIMAccessToken
		}
		if c.GWSServiceAccountFile == "" {
			return ErrMissingGWSServiceAccountFile
		}
		if c.GWSUserEmail == "" {
			return ErrMissingGWSUserEmail
		}
	}

	for _, field := range c.SyncUserFields {
		if field == "" {
			continue
		}
		if err := model.ValidateSyncUserField(field); err != nil {
			return fmt.Errorf("invalid sync_user_fields configuration: %w", err)
		}
	}

	return nil
}
