// Package cmd provides the root command and configuration for the idpscimcli CLI application.
package cmd

import (
	"io"
	"log"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/slashdevops/httpx"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/slashdevops/secret"

	"github.com/slashdevops/idp-scim-sync/internal/config"
	"github.com/slashdevops/idp-scim-sync/internal/setup"
	"github.com/slashdevops/idp-scim-sync/internal/version"
)

var (
	cfg        config.Config
	reqTimeout time.Duration
	maxTimeout time.Duration
	outFormat  string
)

// stdout and stderr are the only way this program writes to the process's
// standard streams. Each removes every registered credential, so nothing the
// program prints, logs or returns can carry one.
var (
	stdout = secret.NewWriter(os.Stdout) //nolint:forbidigo // the one sanctioned use: wrapped in a secret.Writer
	stderr = secret.NewWriter(os.Stderr) //nolint:forbidigo // the one sanctioned use: wrapped in a secret.Writer
)

// commands root
var rootCmd = &cobra.Command{
	// execute logs the error through slog and prints usage to stderr, so
	// cobra must print neither.
	SilenceErrors: true,
	SilenceUsage:  true,
	Use:           "idpscimcli",
	Version:       version.Version,
	Short:         "Check your AWS Single Sign-On (SSO) / Google Workspace Groups/Users",
	Long: `
This is a Command-Line Interfaced (CLI) to help you validate and check your source and target Single Sign-On endpoints.
Check your AWS Single Sign-On (SSO) / Google Workspace Groups users and groups and validate your filters over Google Workspace users and groups.`,
}

// Execute validates the configuration and executes the command.
//
// Every output path goes through a secret.Writer before anything can be
// written: the log package, the default slog logger used until the
// configured one is installed, and cobra's usage, error and command output.
func Execute() {
	setup.ConfigureRedaction()
	log.SetOutput(stderr)
	slog.SetDefault(slog.New(slog.NewTextHandler(stderr, nil)))
	rootCmd.SetOut(stdout)
	rootCmd.SetErr(stderr)

	if err := execute("command failed"); err != nil {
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
	maxTimeout = time.Second * 10

	cobra.OnInitialize(initConfig)

	rootCmd.PersistentFlags().StringVarP(&cfg.ConfigFile, "config-file", "c", config.DefaultConfigFile, "configuration file")

	// global configuration for commands
	rootCmd.PersistentFlags().BoolVarP(&cfg.Debug, "debug", "d", config.DefaultDebug, "enable log debug level")
	rootCmd.PersistentFlags().StringVarP(&cfg.LogFormat, "log-format", "f", config.DefaultLogFormat, "set the log format")
	rootCmd.PersistentFlags().StringVarP(&cfg.LogLevel, "log-level", "l", config.DefaultLogLevel, "set the log level")
	rootCmd.PersistentFlags().DurationVarP(&reqTimeout, "timeout", "", maxTimeout, "requests timeout")
	rootCmd.PersistentFlags().StringVar(&outFormat, "output-format", "json", "output format (json|yaml)")
}

// initConfig reads in config file and ENV variables if set.
func initConfig() {
	viper.SetEnvPrefix("idpscim") // allow to read in from environment

	envVars := []string{
		"log_level",
		"log_format",
		"gws_user_email",
		"gws_service_account_file",
		"gws_groups_filter",
		"gws_users_filter",
		"aws_scim_access_token",
		"aws_scim_endpoint",
	}
	for _, e := range envVars {
		if err := viper.BindEnv(e); err != nil {
			slog.Error("cannot bind environment variable", "error", err)
			os.Exit(1)
		}
	}

	home, err := os.UserHomeDir()
	if err != nil {
		slog.Error("cannot get user home directory", "error", err)
		os.Exit(1)
	}
	viper.AddConfigPath(home)

	currentDir, err := os.Getwd()
	if err != nil {
		slog.Error("cannot get current directory", "error", err)
		os.Exit(1)
	}
	viper.AddConfigPath(currentDir)

	fileDir := filepath.Dir(cfg.ConfigFile)
	viper.AddConfigPath(fileDir)

	fileExtension := filepath.Ext(cfg.ConfigFile)
	fileExtensionName := fileExtension[1:]
	viper.SetConfigType(fileExtensionName)

	fileNameExt := filepath.Base(cfg.ConfigFile)
	fileName := strings.TrimSuffix(fileNameExt, fileExtension)
	viper.SetConfigName(fileName)

	slog.Debug("configuration file", "dir", fileDir, "name", fileName, "ext", fileExtension)

	if err := viper.ReadInConfig(); err == nil {
		slog.Info("using config file", "file", viper.ConfigFileUsed())
	}

	if err := viper.Unmarshal(&cfg, viper.DecodeHook(config.DecodeHook())); err != nil {
		slog.Error("cannot unmarshal config", "error", err)
		os.Exit(1)
	}

	// A key pasted where its path belongs is a credential from this moment.
	if config.LooksLikeServiceAccountJSON(cfg.GWSServiceAccountFile) {
		secret.Register(cfg.GWSServiceAccountFile)
	}

	if cfg.Debug {
		cfg.LogLevel = "debug"
	}

	// Configure the logger once the config is parsed, so level and format are
	// known. setup.Logger is shared with idpscim so the two binaries cannot
	// drift apart in log behaviour.
	setup.Logger(stdout, cfg.LogLevel, cfg.LogFormat)
}

// newSCIMHTTPClient creates an HTTP client configured for AWS SCIM API calls
// with jitter backoff and connection pooling.
func newSCIMHTTPClient() *http.Client {
	return httpx.NewClientBuilder().
		WithMaxRetries(10).
		WithRetryStrategy(httpx.JitterBackoffStrategy).
		WithRetryBaseDelay(500 * time.Millisecond).
		WithRetryMaxDelay(10 * time.Second).
		WithMaxIdleConns(100).
		WithMaxIdleConnsPerHost(100).
		Build()
}

// newGWSHTTPClient creates an HTTP client configured for Google Workspace API calls
// with exponential backoff.
func newGWSHTTPClient() *http.Client {
	return httpx.NewClientBuilder().
		WithMaxRetries(3).
		WithRetryStrategy(httpx.ExponentialBackoffStrategy).
		WithRetryBaseDelay(500 * time.Millisecond).
		WithRetryMaxDelay(10 * time.Second).
		Build()
}
