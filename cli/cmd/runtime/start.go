package runtime

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/joho/godotenv"
	"github.com/kelseyhightower/envconfig"
	"github.com/redis/go-redis/v9"
	"github.com/rilldata/rill/cli/pkg/cmdutil"
	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/pkg/activity"
	"github.com/rilldata/rill/runtime/pkg/debugserver"
	"github.com/rilldata/rill/runtime/pkg/email"
	"github.com/rilldata/rill/runtime/pkg/graceful"
	"github.com/rilldata/rill/runtime/pkg/logutil"
	"github.com/rilldata/rill/runtime/pkg/observability"
	"github.com/rilldata/rill/runtime/pkg/ratelimit"
	"github.com/rilldata/rill/runtime/pkg/safehttp"
	"github.com/rilldata/rill/runtime/server"
	"github.com/rilldata/rill/runtime/storage"
	"github.com/spf13/cobra"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"golang.org/x/sync/errgroup"
	"google.golang.org/protobuf/types/known/structpb"

	// Load connectors and reconcilers for runtime
	_ "github.com/rilldata/rill/runtime/drivers/admin"
	_ "github.com/rilldata/rill/runtime/drivers/athena"
	_ "github.com/rilldata/rill/runtime/drivers/azure"
	_ "github.com/rilldata/rill/runtime/drivers/bedrock"
	_ "github.com/rilldata/rill/runtime/drivers/bigquery"
	_ "github.com/rilldata/rill/runtime/drivers/claude"
	_ "github.com/rilldata/rill/runtime/drivers/clickhouse"
	_ "github.com/rilldata/rill/runtime/drivers/databricks"
	_ "github.com/rilldata/rill/runtime/drivers/druid"
	_ "github.com/rilldata/rill/runtime/drivers/duckdb"
	_ "github.com/rilldata/rill/runtime/drivers/file"
	_ "github.com/rilldata/rill/runtime/drivers/gcs"
	_ "github.com/rilldata/rill/runtime/drivers/gemini"
	_ "github.com/rilldata/rill/runtime/drivers/https"
	_ "github.com/rilldata/rill/runtime/drivers/mcp"
	_ "github.com/rilldata/rill/runtime/drivers/mock/ai"
	_ "github.com/rilldata/rill/runtime/drivers/mysql"
	_ "github.com/rilldata/rill/runtime/drivers/openai"
	_ "github.com/rilldata/rill/runtime/drivers/pinot"
	_ "github.com/rilldata/rill/runtime/drivers/postgres"
	_ "github.com/rilldata/rill/runtime/drivers/redshift"
	_ "github.com/rilldata/rill/runtime/drivers/s3"
	_ "github.com/rilldata/rill/runtime/drivers/salesforce"
	_ "github.com/rilldata/rill/runtime/drivers/slack"
	_ "github.com/rilldata/rill/runtime/drivers/snowflake"
	_ "github.com/rilldata/rill/runtime/drivers/sqlite"
	_ "github.com/rilldata/rill/runtime/drivers/starrocks"
	_ "github.com/rilldata/rill/runtime/reconcilers"
	_ "github.com/rilldata/rill/runtime/resolvers"
)

// Config describes runtime server config derived from environment variables.
// Env var keys must be prefixed with RILL_RUNTIME_ and are converted from snake_case to CamelCase.
// For example RILL_RUNTIME_HTTP_PORT is mapped to Config.HTTPPort.
type Config struct {
	// MetastoreDriver specifies the database driver for the metastore.
	MetastoreDriver string `default:"sqlite" split_words:"true"`
	// MetastoreURL specifies the connection string for the metastore database.
	// It defaults to an in-memory SQLite database.
	MetastoreURL string `default:"file:rill?mode=memory&cache=shared" split_words:"true"`
	// MetastoreID is an optional globally unique ID for the metastore.
	// It is currently used to identify backups in object storage.
	MetastoreID string `split_words:"true"`
	// MetastoreBackupsEnable enables periodic backups of the metastore to object storage.
	// It also enables restoring from the latest backup if the metastore is missing and a valid backup exists in object storage.
	// It requires MetastoreID and DataBucket to be set.
	MetastoreBackupsEnable bool `default:"true" split_words:"true"`
	// AdminAccessToken is the deployment's token for the admin service, which the provisioner stores outside the metastore.
	AdminAccessToken string `split_words:"true"`
	// PersistAdminAccessToken saves the admin access token in the metastore, for runtimes whose provisioner doesn't pass it in AdminAccessToken (e.g. static runtimes in local development).
	PersistAdminAccessToken bool `split_words:"true"`

	RedisURL                string                 `default:"" split_words:"true"`
	MetricsExporter         observability.Exporter `default:"prometheus" split_words:"true"`
	TracesExporter          observability.Exporter `default:"" split_words:"true"`
	LogLevel                zapcore.Level          `default:"info" split_words:"true"`
	HTTPPort                int                    `default:"8080" split_words:"true"`
	GRPCPort                int                    `default:"8080" split_words:"true"`
	DebugPort               int                    `default:"6060" split_words:"true"`
	AllowedOrigins          []string               `default:"*" split_words:"true"`
	SessionKeyPairs         []string               `split_words:"true"`
	AuthEnable              bool                   `default:"false" split_words:"true"`
	AuthIssuerURL           string                 `default:"" split_words:"true"`
	AuthAudienceURL         string                 `default:"" split_words:"true"`
	EmailSMTPHost           string                 `split_words:"true"`
	EmailSMTPPort           int                    `split_words:"true"`
	EmailSMTPUsername       string                 `split_words:"true"`
	EmailSMTPPassword       string                 `split_words:"true"`
	EmailSenderEmail        string                 `split_words:"true"`
	EmailSenderName         string                 `split_words:"true"`
	EmailBCC                string                 `split_words:"true"`
	ConnectionCacheSize     int                    `default:"100" split_words:"true"`
	QueryCacheSizeBytes     int64                  `default:"104857600" split_words:"true"` // 100MB by default
	SecurityEngineCacheSize int                    `default:"1000" split_words:"true"`
	LogBufferCapacity       int                    `default:"10000" split_words:"true"`    // 10k log lines
	LogBufferSizeBytes      int64                  `default:"16777216" split_words:"true"` // 16MB by default
	// AllowHostAccess controls whether instance can use host credentials and
	// local_file sources can access directory outside repo
	AllowHostAccess bool `default:"false" split_words:"true"`
	// DeniedCIDRs are internal address ranges that project connections must not reach without host access, in addition to private ranges.
	// It is for internal ranges that look public, such as a Kubernetes service range in Google's address space.
	DeniedCIDRs []string `split_words:"true"`
	// AllowedCIDRs are private address ranges that project connections may reach without host access, such as an object store in the same cluster.
	// DeniedCIDRs take precedence.
	AllowedCIDRs []string `split_words:"true"`
	// DataDir stores data for all instances like duckdb file, temporary downloaded file etc.
	// The data for each instance is stored in a child directory named instance_id
	DataDir string `split_words:"true"`
	// DataBucket is a common GCS bucket to store data for all instances. This data is expected to be persisted across resets.
	DataBucket                string `split_words:"true"`
	DataBucketCredentialsJSON string `split_words:"true"`
	// Sink type of activity client: noop (or empty string), kafka
	ActivitySinkType string `default:"" split_words:"true"`
	// Kafka brokers of an activity client's sink
	ActivitySinkKafkaBrokers string `default:"" split_words:"true"`
	// Kafka topic of an activity client's sink
	ActivitySinkKafkaTopic string `default:"" split_words:"true"`
}

// StartCmd starts a stand-alone runtime server. It only allows configuration using environment variables.
func StartCmd(ch *cmdutil.Helper) *cobra.Command {
	startCmd := &cobra.Command{
		Use:   "start",
		Short: "Start stand-alone runtime server",
		RunE: func(cmd *cobra.Command, args []string) error {
			// Load .env (note: fails silently if .env has errors)
			_ = godotenv.Load()

			// Init config
			var conf Config
			err := envconfig.Process("rill_runtime", &conf)
			if err != nil {
				fmt.Printf("failed to load config: %s\n", err.Error())
				os.Exit(1)
			}

			// Init logger
			cfg := zap.NewProductionConfig()
			cfg.Encoding = logutil.RedactedJSONEncoding
			cfg.Level.SetLevel(conf.LogLevel)
			cfg.EncoderConfig.NameKey = zapcore.OmitKey
			cfg.EncoderConfig.EncodeTime = zapcore.ISO8601TimeEncoder
			logger, err := cfg.Build()
			if err != nil {
				fmt.Printf("error: failed to create logger: %s\n", err.Error())
				os.Exit(1)
			}

			if err := safehttp.SetDeniedPrefixes(conf.DeniedCIDRs); err != nil {
				logger.Fatal("invalid denied CIDRs", zap.Error(err))
			}
			if err := safehttp.SetAllowedPrefixes(conf.AllowedCIDRs); err != nil {
				logger.Fatal("invalid allowed CIDRs", zap.Error(err))
			}
			if !conf.AllowHostAccess {
				routeExtensionRequestsThroughProxy(logger)
			}

			// Init email client
			var sender email.Sender
			if conf.EmailSMTPHost != "" {
				sender, err = email.NewSMTPSender(&email.SMTPOptions{
					SMTPHost:     conf.EmailSMTPHost,
					SMTPPort:     conf.EmailSMTPPort,
					SMTPUsername: conf.EmailSMTPUsername,
					SMTPPassword: conf.EmailSMTPPassword,
					FromEmail:    conf.EmailSenderEmail,
					FromName:     conf.EmailSenderName,
					BCC:          conf.EmailBCC,
				})
			} else {
				sender, err = email.NewConsoleSender(logger, conf.EmailSenderEmail, conf.EmailSenderName)
			}
			if err != nil {
				logger.Fatal("error creating email sender", zap.Error(err))
			}
			emailClient := email.New(sender)

			// Parse session keys as hex strings
			keyPairs := make([][]byte, len(conf.SessionKeyPairs))
			for idx, keyHex := range conf.SessionKeyPairs {
				key, err := hex.DecodeString(keyHex)
				if err != nil {
					logger.Fatal("failed to parse session key from hex string to bytes")
				}
				keyPairs[idx] = key
			}

			// Init observability
			shutdown, err := observability.Start(cmd.Context(), logger, &observability.Options{
				MetricsExporter: conf.MetricsExporter,
				TracesExporter:  conf.TracesExporter,
				ServiceName:     "runtime-server",
				ServiceVersion:  ch.Version.String(),
			})
			if err != nil {
				logger.Fatal("error starting observability", zap.Error(err))
			}
			defer func() {
				// Allow 10 seconds to gracefully shutdown observability
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				err := shutdown(ctx)
				if err != nil {
					logger.Error("observability shutdown failed", zap.Error(err))
				}
			}()

			// Init activity client
			var activityClient *activity.Client
			switch conf.ActivitySinkType {
			case "", "noop":
				activityClient = activity.NewNoopClient()
			case "kafka":
				sink, err := activity.NewKafkaSink(conf.ActivitySinkKafkaBrokers, conf.ActivitySinkKafkaTopic, logger)
				if err != nil {
					logger.Fatal("error creating kafka sink", zap.Error(err))
				}
				activityClient = activity.NewClient(sink, logger)
			case "console":
				sink := activity.NewLoggerSink(logger, zapcore.InfoLevel)
				activityClient = activity.NewClient(sink, logger)
			default:
				logger.Fatal("unknown activity sink type", zap.String("type", conf.ActivitySinkType))
			}
			defer activityClient.Close(context.Background())

			// Add service info to the activity client
			activityClient = activityClient.WithServiceName("runtime-server")
			if ch.Version.Number != "" || ch.Version.Commit != "" {
				activityClient = activityClient.WithServiceVersion(ch.Version.Number, ch.Version.Commit)
			}
			if ch.Version.IsDev() {
				activityClient = activityClient.WithIsDev()
			}

			// storage client
			var bucketConfig map[string]interface{}
			if conf.DataBucket != "" {
				bucketConfig = map[string]interface{}{
					"bucket":                              conf.DataBucket,
					"google_application_credentials_json": conf.DataBucketCredentialsJSON,
				}
			}
			storage, err := storage.New(conf.DataDir, bucketConfig)
			if err != nil {
				logger.Fatal("error: could not create storage client", zap.Error(err))
			}

			// Create ctx that cancels on termination signals
			ctx := graceful.WithCancelOnTerminate(context.Background())
			// Init runtime
			metastoreConfig, err := structpb.NewStruct(map[string]any{
				"dsn":            conf.MetastoreURL,
				"id":             conf.MetastoreID,
				"backups_enable": conf.MetastoreBackupsEnable,
			})
			if err != nil {
				logger.Fatal("could not create metastore config", zap.Error(err))
			}
			opts := &runtime.Options{
				ConnectionCacheSize:          conf.ConnectionCacheSize,
				MetastoreConnector:           "metastore",
				QueryCacheSizeBytes:          conf.QueryCacheSizeBytes,
				SecurityEngineCacheSize:      conf.SecurityEngineCacheSize,
				ControllerLogBufferCapacity:  conf.LogBufferCapacity,
				ControllerLogBufferSizeBytes: conf.LogBufferSizeBytes,
				AllowHostAccess:              conf.AllowHostAccess,
				SystemConnectors: []*runtimev1.Connector{
					{
						Type:   conf.MetastoreDriver,
						Name:   "metastore",
						Config: metastoreConfig,
					},
				},
				Version:                 ch.Version,
				EnableConfigReloader:    true,
				AdminAccessToken:        conf.AdminAccessToken,
				PersistAdminAccessToken: conf.PersistAdminAccessToken,
			}
			rt, err := runtime.New(ctx, opts, logger, storage, activityClient, emailClient)
			if err != nil {
				logger.Fatal("error: could not create runtime", zap.Error(err))
			}
			defer rt.Close()

			var limiter ratelimit.Limiter
			if conf.RedisURL == "" {
				limiter = ratelimit.NewNoop()
			} else {
				opts, err := redis.ParseURL(conf.RedisURL)
				if err != nil {
					logger.Fatal("failed to parse redis url", zap.Error(err))
				}
				limiter = ratelimit.NewRedis(redis.NewClient(opts))
			}

			// Init server
			srvOpts := &server.Options{
				HTTPPort:        conf.HTTPPort,
				GRPCPort:        conf.GRPCPort,
				AllowedOrigins:  conf.AllowedOrigins,
				ServePrometheus: conf.MetricsExporter == observability.PrometheusExporter,
				SessionKeyPairs: keyPairs,
				AuthEnable:      conf.AuthEnable,
				AuthIssuerURL:   conf.AuthIssuerURL,
				AuthAudienceURL: conf.AuthAudienceURL,
			}
			s, err := server.NewServer(ctx, srvOpts, rt, logger, limiter, activityClient)
			if err != nil {
				logger.Fatal("error: could not create server", zap.Error(err))
			}

			// Run server
			group, cctx := errgroup.WithContext(ctx)
			group.Go(func() error { return s.ServeHTTP(cctx, nil, false) })
			group.Go(func() error {
				// Exit on unrecoverable runtime errors so the orchestrator restarts the process.
				select {
				case err := <-rt.Fatal():
					return err
				case <-cctx.Done():
					return nil
				}
			})
			if conf.DebugPort != 0 {
				group.Go(func() error { return debugserver.ServeHTTP(cctx, conf.DebugPort) })
			}
			err = group.Wait()
			if err != nil && !errors.Is(err, context.Canceled) {
				logger.Error("server crashed", zap.Error(err))
				return err // Non-zero exit code
			}

			logger.Info("server shutdown gracefully")
			return nil
		},
	}
	return startCmd
}

// routeExtensionRequestsThroughProxy points the HTTP clients of DuckDB's Delta and Azure extensions at the proxy that refuses private addresses,
// which DuckDB's own requests use when access is restricted (see the duckdb driver's restrictedAccess).
// Those clients ignore DuckDB's proxy settings, but read ALL_PROXY from the environment.
// Go's HTTP clients ignore ALL_PROXY, so this does not affect them.
func routeExtensionRequestsThroughProxy(logger *zap.Logger) {
	addr, err := safehttp.ProxyAddress()
	if err != nil {
		logger.Fatal("failed to start the proxy for DuckDB extensions", zap.Error(err))
	}
	// Clients use HTTP_PROXY and HTTPS_PROXY instead of ALL_PROXY when they are set, and skip the proxy for the hosts in NO_PROXY.
	if os.Getenv("HTTP_PROXY") != "" || os.Getenv("HTTPS_PROXY") != "" || os.Getenv("http_proxy") != "" || os.Getenv("https_proxy") != "" {
		logger.Warn("HTTP_PROXY or HTTPS_PROXY is set, so DuckDB's Delta and Azure extensions use it instead of the proxy that refuses private addresses")
	} else {
		for _, k := range []string{"NO_PROXY", "no_proxy"} {
			if err := os.Unsetenv(k); err != nil {
				logger.Fatal("failed to unset environment variable", zap.String("name", k), zap.Error(err))
			}
		}
	}
	for _, k := range []string{"ALL_PROXY", "all_proxy"} {
		if err := os.Setenv(k, "http://"+addr); err != nil {
			logger.Fatal("failed to set environment variable", zap.String("name", k), zap.Error(err))
		}
	}
}
