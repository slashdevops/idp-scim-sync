package setup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"
	"github.com/slashdevops/httpx"
	"github.com/spf13/viper"
	"golang.org/x/sync/errgroup"

	"github.com/slashdevops/secret"

	"github.com/slashdevops/idp-scim-sync/internal/config"
	"github.com/slashdevops/idp-scim-sync/internal/core"
	"github.com/slashdevops/idp-scim-sync/internal/idp"
	"github.com/slashdevops/idp-scim-sync/internal/model"
	"github.com/slashdevops/idp-scim-sync/internal/repository"
	"github.com/slashdevops/idp-scim-sync/internal/scim"
	"github.com/slashdevops/idp-scim-sync/internal/version"
	"github.com/slashdevops/idp-scim-sync/pkg/aws"
	"github.com/slashdevops/idp-scim-sync/pkg/google"
)

// ConfigureRedaction sets how the default secret registry matches the
// Google Workspace service-account key in output: only its private_key and
// private_key_id are secret, so the project ID, client ID and Google URLs it
// also holds stay readable wherever they appear, such as in group addresses.
// The whole key is still matched in every encoding.
//
// Both binaries call it first. It applies in place, so its order relative to
// registering a value does not matter.
func ConfigureRedaction() {
	secret.Configure(secret.WithFragmenter(secret.JSONFields("private_key", "private_key_id")))
}

// ErrServiceAccountContentAsPath is returned when the service-account file
// setting holds the content of a key rather than a path to one. The error
// deliberately does not repeat the value.
var ErrServiceAccountContentAsPath = errors.New("the Google Workspace service account file setting holds the content of a key, not a path to a file; pass the path to the key file instead")

// Logger builds a slog.Logger for the given level and format, writing to w,
// installs it as the process default, and returns it.
//
// Both binaries route through this function so their logging behaviour cannot
// drift apart. They pass a *secret.Writer as w, so no registered credential
// reaches the log whatever a call site logs.
func Logger(w io.Writer, logLevel, logFormat string) *slog.Logger {
	logger := slog.New(Handler(w, logLevel, logFormat))
	slog.SetDefault(logger)

	return logger
}

// Handler returns an slog.Handler for the given level and format, writing to
// w. Logger uses it; the binaries also use it to report a failed run on
// stderr in the configured format.
func Handler(w io.Writer, logLevel, logFormat string) slog.Handler {
	logHandlerOptions := handlerOptions(logLevel)

	switch strings.ToLower(logFormat) {
	case "json":
		return slog.NewJSONHandler(w, logHandlerOptions)
	case "text":
		return slog.NewTextHandler(w, logHandlerOptions)
	default:
		slog.Warn("unknown log format, using text", "format", logFormat)
		return slog.NewTextHandler(w, logHandlerOptions)
	}
}

// handlerOptions maps a configured log level onto slog handler options.
//
// "fatal" and "panic" are accepted because config.Validate has always allowed
// them — they predate the move from logrus to log/slog, which has no equivalent
// levels. Rather than silently degrading them to info (which is what the old
// default branch did, complete with a misleading "unknown log level" warning),
// they map to slog.LevelError, the closest slog equivalent. Existing
// deployments configured with either value keep working and now get the
// severity they asked for.
func handlerOptions(logLevel string) *slog.HandlerOptions {
	switch strings.ToLower(logLevel) {
	case "debug":
		return &slog.HandlerOptions{Level: slog.LevelDebug, AddSource: true}
	case "info":
		return &slog.HandlerOptions{Level: slog.LevelInfo}
	case "warn":
		return &slog.HandlerOptions{Level: slog.LevelWarn}
	case "error", "fatal", "panic":
		return &slog.HandlerOptions{Level: slog.LevelError, AddSource: true}
	default:
		slog.Warn("unknown log level, setting it to info", "level", logLevel)
		return &slog.HandlerOptions{Level: slog.LevelInfo}
	}
}

// Configuration sets up the configuration
func Configuration(cfg *config.Config) error {
	viper.SetEnvPrefix("idpscim") // allow to read in from environment

	envVars := []string{
		"log_level",
		"log_format",
		"sync_method",
		"aws_s3_bucket_name",
		"aws_s3_bucket_key",
		"gws_user_email",
		"gws_user_email_secret_name",
		"gws_service_account_file",
		"gws_service_account_file_secret_name",
		"gws_groups_filter",
		"aws_scim_access_token",
		"aws_scim_access_token_secret_name",
		"aws_scim_endpoint",
		"aws_scim_endpoint_secret_name",
		"use_secrets_manager",
		"sync_user_fields",
	}
	for _, e := range envVars {
		if err := viper.BindEnv(e); err != nil {
			return fmt.Errorf("cannot bind environment variable: %w", err)
		}
	}

	// when use a lambda, we need to read the config from the environment only
	// so, this is to read the config from file
	if !cfg.IsLambda {
		home, err := os.UserHomeDir()
		if err != nil {
			return fmt.Errorf("cannot get user home directory: %w", err)
		}
		viper.AddConfigPath(home)

		currentDir, err := os.Getwd()
		if err != nil {
			return fmt.Errorf("cannot get current directory: %w", err)
		}
		viper.AddConfigPath(currentDir)

		fileDir := filepath.Dir(cfg.ConfigFile)
		viper.AddConfigPath(fileDir)

		// Search config in home directory with name "downloader" (without extension).
		fileExtension := filepath.Ext(cfg.ConfigFile)
		fileExtensionName := fileExtension[1:]
		viper.SetConfigType(fileExtensionName)

		fileNameExt := filepath.Base(cfg.ConfigFile)
		fileName := fileNameExt[0 : len(fileNameExt)-len(fileExtension)]
		viper.SetConfigName(fileName)

		slog.Debug("configuration file", "dir", fileDir, "name", fileName, "extension", fileExtension)

		if err := viper.ReadInConfig(); err == nil {
			slog.Info("using config file", "file", viper.ConfigFileUsed())
		}
	}

	if err := viper.Unmarshal(cfg, viper.DecodeHook(config.DecodeHook())); err != nil {
		return fmt.Errorf("cannot unmarshal config: %w", err)
	}

	// A key pasted where its path belongs is a credential from this moment:
	// registering it means no later output can carry it, not even the
	// "cannot open <path>" error it would otherwise produce.
	if config.LooksLikeServiceAccountJSON(cfg.GWSServiceAccountFile) {
		secret.Register(cfg.GWSServiceAccountFile)
	}

	if cfg.Debug {
		cfg.LogLevel = "debug"
	}

	return nil
}

// secretsFetcher reads a secret value by name. It is the subset of
// aws.SecretsManagerService that Secrets depends on, declared here so the
// concurrent fetch below can be exercised without an AWS client.
type secretsFetcher interface {
	GetSecretValue(ctx context.Context, secretKey string) (string, error)
}

// Secrets populates the secret-backed fields of cfg from AWS Secrets Manager.
//
// ctx governs the whole operation: it is used to load the AWS configuration and
// is passed through to every secret read, so a Lambda nearing its deadline can
// actually abandon the requests instead of leaving them running until the
// runtime freezes the environment.
func Secrets(ctx context.Context, cfg *config.Config) error {
	slog.Info("reading secrets from AWS Secrets Manager")

	awsConf, err := aws.NewDefaultConf(ctx)
	if err != nil {
		return fmt.Errorf("cannot load aws config: %w", err)
	}

	svc := secretsmanager.NewFromConfig(awsConf)

	secrets, err := aws.NewSecretsManagerService(svc)
	if err != nil {
		return fmt.Errorf("cannot create aws secrets manager service: %w", err)
	}

	return fetchSecrets(ctx, secrets, cfg)
}

// fetchSecrets reads the four secrets concurrently and assigns each to its
// field in cfg.
//
// The two credentials go into secret.String fields, which registers them with
// every secret.Writer the moment they arrive. The service-account key goes into
// GWSServiceAccount, never into the path field GWSServiceAccountFile.
//
// The four goroutines write to four distinct fields, so no lock is needed. They
// share one errgroup context, so the first failure cancels whichever reads are
// still outstanding rather than letting them run to completion for a result the
// caller will discard.
func fetchSecrets(ctx context.Context, secrets secretsFetcher, cfg *config.Config) error {
	reads := []struct {
		set  func(string)
		name string
	}{
		{name: cfg.GWSUserEmailSecretName, set: func(v string) { cfg.GWSUserEmail = v }},
		{name: cfg.GWSServiceAccountFileSecretName, set: func(v string) { cfg.GWSServiceAccount = secret.New(v) }},
		{name: cfg.AWSSCIMAccessTokenSecretName, set: func(v string) { cfg.AWSSCIMAccessToken = secret.New(v) }},
		{name: cfg.AWSSCIMEndpointSecretName, set: func(v string) { cfg.AWSSCIMEndpoint = v }},
	}

	g, ctx := errgroup.WithContext(ctx)

	for _, read := range reads {
		g.Go(func() error {
			slog.Debug("reading secret", "name", read.name)

			value, err := secrets.GetSecretValue(ctx, read.name)
			if err != nil {
				return fmt.Errorf("cannot get secretmanager value for %q: %w", read.name, err)
			}

			read.set(value)

			return nil
		})
	}

	return g.Wait()
}

// ServiceAccountKey returns the Google Workspace service-account key that cfg
// points at, as a secret.String.
//
//   - From AWS Secrets Manager (always in Lambda): the secret's value is the
//     key itself. Outside Lambda, a value that is not JSON is taken as a path
//     to the key file, which keeps working any deployment that stored a path
//     in the secret.
//   - Otherwise: the key is read from the file at GWSServiceAccountFile.
func ServiceAccountKey(cfg *config.Config) (secret.String, error) {
	if !cfg.GWSServiceAccount.IsZero() {
		if cfg.IsLambda || config.LooksLikeServiceAccountJSON(cfg.GWSServiceAccount.Reveal()) {
			return cfg.GWSServiceAccount, nil
		}

		return ReadServiceAccountFile(cfg.GWSServiceAccount.Reveal())
	}

	if cfg.IsLambda {
		return secret.String{}, fmt.Errorf("the Google Workspace service account key from secret %q is empty", cfg.GWSServiceAccountFileSecretName)
	}

	return ReadServiceAccountFile(cfg.GWSServiceAccountFile)
}

// ReadServiceAccountFile reads a service-account key file and returns its
// content as a secret.String. It refuses a value that is itself a key, with
// an error that does not repeat it.
func ReadServiceAccountFile(path string) (secret.String, error) {
	if config.LooksLikeServiceAccountJSON(path) {
		secret.Register(path)
		return secret.String{}, ErrServiceAccountContentAsPath
	}

	content, err := os.ReadFile(path)
	if err != nil {
		return secret.String{}, fmt.Errorf("cannot read google workspace service account file: %w", err)
	}

	return secret.New(string(content)), nil
}

// SyncService sets up the sync service
func SyncService(ctx context.Context, cfg *config.Config) (*core.SyncService, error) {
	serviceAccountKey, err := ServiceAccountKey(cfg)
	if err != nil {
		return nil, err
	}
	// Keep the resolved key, so the config reports it as set and a later
	// resolution does not read the file again.
	cfg.GWSServiceAccount = serviceAccountKey

	idpClient := httpx.NewClientBuilder().
		WithMaxRetries(10).
		WithRetryStrategy(httpx.ExponentialBackoffStrategy).
		WithRetryBaseDelay(500 * time.Millisecond).
		WithRetryMaxDelay(10 * time.Second).
		Build()

	userAgent := fmt.Sprintf("idp-scim-sync/%s", version.Version)

	gServiceConfig := google.DirectoryServiceConfig{
		UserEmail:      cfg.GWSUserEmail,
		ServiceAccount: []byte(serviceAccountKey.Reveal()),
		Scopes:         cfg.GWSServiceAccountScopes,
		UserAgent:      userAgent,
		Client:         idpClient,
	}

	// Google Client Service
	gwsService, err := google.NewService(ctx, gServiceConfig)
	if err != nil {
		return nil, fmt.Errorf("cannot create google service: %w", err)
	}

	// Build the sync field set from configuration
	syncFieldSet := model.NewSyncFieldSet(cfg.SyncUserFields)

	// Google Directory Service
	gwsDS, err := google.NewDirectoryService(gwsService, google.WithSyncFieldSet(syncFieldSet))
	if err != nil {
		return nil, fmt.Errorf("cannot create google directory service: %w", err)
	}

	// Identity Provider Service
	idpService, err := idp.NewIdentityProvider(gwsDS, idp.WithSyncFieldSet(syncFieldSet))
	if err != nil {
		return nil, fmt.Errorf("cannot create identity provider service: %w", err)
	}

	// AWS SCIM Service

	// httpClient with jitter backoff to avoid thundering herd on 429 rate limits
	scimClient := httpx.NewClientBuilder().
		WithMaxRetries(10).
		WithRetryStrategy(httpx.JitterBackoffStrategy).
		WithRetryBaseDelay(500 * time.Millisecond).
		WithRetryMaxDelay(10 * time.Second).
		Build()

	awsSCIM, err := aws.NewSCIMService(scimClient, cfg.AWSSCIMEndpoint, cfg.AWSSCIMAccessToken.Reveal())
	if err != nil {
		return nil, fmt.Errorf("cannot create aws scim service: %w", err)
	}
	awsSCIM.UserAgent = userAgent

	scimService, err := scim.NewProvider(awsSCIM)
	if err != nil {
		return nil, fmt.Errorf("cannot create scim provider: %w", err)
	}

	awsConf, err := aws.NewDefaultConf(context.Background())
	if err != nil {
		return nil, fmt.Errorf("cannot load aws config: %w", err)
	}

	s3Client := s3.NewFromConfig(awsConf)
	repo, err := repository.NewS3Repository(s3Client, repository.WithBucket(cfg.AWSS3BucketName), repository.WithKey(cfg.AWSS3BucketKey))
	if err != nil {
		return nil, fmt.Errorf("cannot create s3 repository: %w", err)
	}

	ss, err := core.NewSyncService(idpService, scimService, repo, core.WithIdentityProviderGroupsFilter(cfg.GWSGroupsFilter))
	if err != nil {
		return nil, fmt.Errorf("cannot create sync service: %w", err)
	}

	return ss, nil
}
