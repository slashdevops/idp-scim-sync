// Package cmd provides the root command and configuration for the idpscim CLI application.
package cmd

import (
	"context"
	"fmt"
	"io"
	"log"
	"log/slog"
	"os"
	"time"

	"github.com/aws/aws-lambda-go/lambda"
	"github.com/spf13/cobra"

	"github.com/slashdevops/secret"

	"github.com/slashdevops/idp-scim-sync/internal/config"
	"github.com/slashdevops/idp-scim-sync/internal/setup"
	"github.com/slashdevops/idp-scim-sync/internal/version"
)

var cfg config.Config

// stdout and stderr are the only way this program writes to the process's
// standard streams. Each removes every registered credential, so nothing the
// program prints, logs or returns can carry one.
var (
	stdout = secret.NewWriter(os.Stdout) //nolint:forbidigo // the one sanctioned use: wrapped in a secret.Writer
	stderr = secret.NewWriter(os.Stderr) //nolint:forbidigo // the one sanctioned use: wrapped in a secret.Writer
)

// rootCmd represents the base command when called without any subcommands
var rootCmd = &cobra.Command{
	// execute logs the error through slog and prints usage to stderr, so
	// cobra must print neither.
	SilenceErrors: true,
	SilenceUsage:  true,
	Use:           "idpscim",
	Version:       version.Version,
	Short:         "Sync your AWS Single Sign-On (SSO) with Google Workspace",
	Long: `
Sync your Google Workspace Groups and Users to AWS Single Sign-On using
AWS SSO SCIM API (https://docs.aws.amazon.com/singlesignon/latest/developerguide/what-is-scim.html).`,
	RunE: func(cmd *cobra.Command, args []string) error {
		return run(cmd.Context())
	},
}

// Execute adds all child commands to the root command and sets flags appropriately.
// This is called by main.main(). It only needs to happen once to the rootCmd.
//
// Every output path goes through a secret.Writer before anything can be
// written: the log package (which the Lambda runtime client uses to log a
// failed invocation), the default slog logger used until the configured one is
// installed, and cobra's usage and error output.
func Execute() {
	setup.ConfigureRedaction()
	log.SetOutput(stderr)
	slog.SetDefault(slog.New(slog.NewTextHandler(stderr, nil)))
	rootCmd.SetOut(stdout)
	rootCmd.SetErr(stderr)

	if cfg.IsLambda {
		// The error is returned to the Lambda Runtime API, which stores it in
		// the invocation result and logs it; it never passes through a Writer.
		lambda.Start(func() error {
			return secret.ScrubError(execute("sync failed"))
		})
	}

	if err := execute("sync failed"); err != nil {
		os.Exit(1)
	}
}

// execute runs the command tree and reports a failure on stderr, where cobra
// always reported it: one log record in the configured format, then usage.
//
// cobra would print usage on error to the command's out writer, which is
// stdout once SetOut is called. SilenceUsage stops that, and usage is printed
// here instead.
func execute(msg string) error {
	cmd, err := rootCmd.ExecuteC()
	if err != nil {
		slog.New(setup.Handler(stderr, cfg.LogLevel, cfg.LogFormat)).Error(msg, "error", err)
		_, _ = io.WriteString(stderr, cmd.UsageString()+"\n")
	}

	return err
}

func init() {
	cfg = config.New()
	cfg.IsLambda = len(os.Getenv("LAMBDA_TASK_ROOT")) > 0

	cobra.OnInitialize(func() {
		if err := setup.Configuration(&cfg); err != nil {
			slog.Error("cannot setup configuration", "error", err)
			os.Exit(1)
		}
		setup.Logger(stdout, cfg.LogLevel, cfg.LogFormat)

		if cfg.IsLambda || cfg.UseSecretsManager {
			// OnInitialize runs inside cobra's execute(), by which point the
			// command context is set; fall back to Background defensively so a
			// future call path cannot pass a nil context down to errgroup.
			ctx := rootCmd.Context()
			if ctx == nil {
				ctx = context.Background()
			}

			if err := setup.Secrets(ctx, &cfg); err != nil {
				slog.Error("cannot get secrets", "error", err)
				os.Exit(1)
			}
		}
	})

	rootCmd.PersistentFlags().StringVarP(&cfg.ConfigFile, "config-file", "c", config.DefaultConfigFile, "configuration file")
	rootCmd.PersistentFlags().BoolVarP(&cfg.Debug, "debug", "d", config.DefaultDebug, "fast way to set the log-level to debug")
	rootCmd.PersistentFlags().StringVarP(&cfg.LogFormat, "log-format", "f", config.DefaultLogFormat, "set the log format")
	rootCmd.PersistentFlags().StringVarP(&cfg.LogLevel, "log-level", "l", config.DefaultLogLevel, "set the log level [debug|info|warn|error]; fatal and panic are accepted as aliases for error")
	rootCmd.PersistentFlags().VarP(&cfg.AWSSCIMAccessToken, "aws-scim-access-token", "t", "AWS SSO SCIM API Access Token")
	rootCmd.PersistentFlags().StringVarP(&cfg.AWSSCIMAccessTokenSecretName, "aws-scim-access-token-secret-name", "j", config.DefaultAWSSCIMAccessTokenSecretName, "AWS Secrets Manager secret name for AWS SSO SCIM API Access Token")
	rootCmd.PersistentFlags().StringVarP(&cfg.AWSSCIMEndpoint, "aws-scim-endpoint", "e", "", "AWS SSO SCIM API Endpoint")
	rootCmd.PersistentFlags().StringVarP(&cfg.AWSSCIMEndpointSecretName, "aws-scim-endpoint-secret-name", "n", config.DefaultAWSSCIMEndpointSecretName, "AWS Secrets Manager secret name for AWS SSO SCIM API Endpoint")
	rootCmd.PersistentFlags().StringVarP(&cfg.AWSS3BucketName, "aws-s3-bucket-name", "b", "", "AWS S3 Bucket name to store the state")
	rootCmd.PersistentFlags().StringVarP(&cfg.AWSS3BucketKey, "aws-s3-bucket-key", "k", config.DefaultAWSS3BucketKey, "AWS S3 Bucket key to store the state")
	rootCmd.PersistentFlags().StringVarP(&cfg.GWSServiceAccountFile, "gws-service-account-file", "s", config.DefaultGWSServiceAccountFile, "Google Workspace service account file")
	rootCmd.PersistentFlags().StringVarP(&cfg.GWSServiceAccountFileSecretName, "gws-service-account-file-secret-name", "o", config.DefaultGWSServiceAccountFileSecretName, "AWS Secrets Manager secret name for Google Workspace service account file")
	rootCmd.PersistentFlags().StringVarP(&cfg.GWSUserEmail, "gws-user-email", "u", "", "GWS user email with allowed access to the Google Workspace Service Account")
	rootCmd.PersistentFlags().StringVarP(&cfg.GWSUserEmailSecretName, "gws-user-email-secret-name", "p", config.DefaultGWSUserEmailSecretName, "AWS Secrets Manager secret name for GWS user email with allowed access to the Google Workspace Service Account")
	rootCmd.Flags().StringSliceVarP(&cfg.GWSGroupsFilter, "gws-groups-filter", "q", []string{""}, "GWS Groups query parameter, example: --gws-groups-filter 'name:Admin* email:admin*' --gws-groups-filter 'name:Power* email:power*'")
	rootCmd.PersistentFlags().StringVarP(&cfg.SyncMethod, "sync-method", "m", config.DefaultSyncMethod, "Sync method to use [groups]")
	rootCmd.PersistentFlags().BoolVarP(&cfg.UseSecretsManager, "use-secrets-manager", "g", config.DefaultUseSecretsManager, "use AWS Secrets Manager content or not (default false)")
	rootCmd.Flags().StringSliceVar(&cfg.SyncUserFields, "sync-user-fields", nil, "optional user fields to sync (e.g., phoneNumbers,addresses,enterpriseData); default: all fields")
}

func run(ctx context.Context) error {
	if cfg.SyncMethod != "groups" {
		return fmt.Errorf("unknown sync method: %s, only 'groups' are implemented", cfg.SyncMethod)
	}

	slog.Info("starting sync groups", "codeVersion", version.Version)
	timeStart := time.Now()

	ss, err := setup.SyncService(ctx, &cfg)
	if err != nil {
		return fmt.Errorf("cannot create sync service: %w", err)
	}

	// Config implements slog.LogValuer with an allow-list, so this logs no
	// credential whatever fields are added later.
	slog.Debug("app config", "config", cfg)

	if err := ss.SyncGroupsAndTheirMembers(ctx); err != nil {
		return fmt.Errorf("cannot sync groups and their members: %w", err)
	}

	slog.Info("sync groups completed", "duration", time.Since(timeStart).String())

	return nil
}
