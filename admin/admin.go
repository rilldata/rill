package admin

import (
	"context"
	"errors"
	"fmt"
	"time"

	"cloud.google.com/go/storage"
	lru "github.com/hashicorp/golang-lru"
	"github.com/rilldata/rill/admin/billing"
	"github.com/rilldata/rill/admin/billing/payment"
	"github.com/rilldata/rill/admin/database"
	"github.com/rilldata/rill/admin/jobs"
	"github.com/rilldata/rill/admin/provisioner"
	"github.com/rilldata/rill/cli/pkg/version"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/pkg/email"
	"github.com/rilldata/rill/runtime/server/auth"
	"go.uber.org/zap"
)

type Options struct {
	DatabaseDriver             string
	DatabaseDSN                string
	DatabaseEncryptionKeyring  string
	ExternalURL                string
	FrontendURL                string
	ProvisionerSetJSON         string
	DefaultProvisioner         string
	Version                    version.Version
	MetricsProjectOrg          string
	MetricsProjectName         string
	AutoscalerCron             string
	ScaleDownConstraint        int
	AllowMockBilling           bool
	StoppedDeploymentRetention time.Duration
	SlackApp                   SlackAppOptions
}

// SlackAppOptions configures the Rill app for Slack (see admin/slackbot).
// The app is available if the client ID, client secret and signing secret are all set.
type SlackAppOptions struct {
	ClientID      string
	ClientSecret  string
	SigningSecret string
	// APIURL overrides the URL of Slack's Web API (https://slack.com/api/), for tests.
	APIURL string
}

// Available reports whether the Rill app for Slack is configured.
func (o SlackAppOptions) Available() bool {
	return o.ClientID != "" && o.ClientSecret != "" && o.SigningSecret != ""
}

type Service struct {
	DB                         database.DB
	Jobs                       jobs.Client
	URLs                       *URLs
	ProvisionerSet             map[string]provisioner.Provisioner
	Email                      *email.Client
	Github                     Github
	AI                         drivers.AIService
	Assets                     *storage.BucketHandle
	Used                       *usedFlusher
	Logger                     *zap.Logger
	opts                       *Options
	issuer                     *auth.Issuer
	authCache                  *lru.Cache
	Version                    version.Version
	MetricsProjectID           string
	AutoscalerCron             string
	ScaleDownConstraint        int
	AllowMockBilling           bool
	StoppedDeploymentRetention time.Duration
	SlackApp                   SlackAppOptions
	Biller                     billing.Biller
	PaymentProvider            payment.Provider
}

func New(ctx context.Context, opts *Options, logger *zap.Logger, issuer *auth.Issuer, emailClient *email.Client, github Github, aiService drivers.AIService, assets *storage.BucketHandle, biller billing.Biller, p payment.Provider) (*Service, error) {
	// Init db
	db, err := database.Open(opts.DatabaseDriver, opts.DatabaseDSN, opts.DatabaseEncryptionKeyring)
	if err != nil {
		logger.Fatal("error connecting to database", zap.Error(err))
	}

	// Init URLs
	urls, err := NewURLs(opts.ExternalURL, opts.FrontendURL)
	if err != nil {
		logger.Fatal("error parsing URLs", zap.Error(err))
	}

	// Auto-run migrations
	v1, err := db.FindMigrationVersion(ctx)
	if err != nil {
		logger.Fatal("error getting migration version", zap.Error(err))
	}
	err = db.Migrate(ctx)
	if err != nil {
		logger.Fatal("error migrating database", zap.Error(err))
	}
	v2, err := db.FindMigrationVersion(ctx)
	if err != nil {
		logger.Fatal("error getting migration version", zap.Error(err))
	}
	if v1 == v2 {
		logger.Info("database is up to date", zap.Int("version", v2))
	} else {
		logger.Info("database migrated", zap.Int("from_version", v1), zap.Int("to_version", v2))
	}

	// Create provisioner set
	provSet, err := provisioner.NewSet(opts.ProvisionerSetJSON, db, logger)
	if err != nil {
		return nil, err
	}

	// Verify that the specified default provisioner is in the provisioner set
	_, ok := provSet[opts.DefaultProvisioner]
	if !ok {
		return nil, fmt.Errorf("default provisioner %q is not in the provisioner set", opts.DefaultProvisioner)
	}

	// Look for the optional metrics project
	var metricsProjectID string
	if opts.MetricsProjectOrg != "" && opts.MetricsProjectName != "" {
		proj, err := db.FindProjectByName(ctx, opts.MetricsProjectOrg, opts.MetricsProjectName)
		if err != nil {
			logger.Error("error looking up metrics project", zap.Error(err))
			// Not returning the error since that causes a circular dependency. Remember that evening in Amsterdam?
		} else {
			metricsProjectID = proj.ID
		}
	}

	// Create the auth token cache. See auth_token.go for details.
	authCache, err := lru.New(_authCacheSize)
	if err != nil {
		return nil, fmt.Errorf("error creating auth token cache: %w", err)
	}

	return &Service{
		DB:                         db,
		URLs:                       urls,
		ProvisionerSet:             provSet,
		Email:                      emailClient,
		Github:                     github,
		AI:                         aiService,
		Assets:                     assets,
		Used:                       newUsedFlusher(logger, db),
		Logger:                     logger,
		opts:                       opts,
		issuer:                     issuer,
		authCache:                  authCache,
		Version:                    opts.Version,
		MetricsProjectID:           metricsProjectID,
		AutoscalerCron:             opts.AutoscalerCron,
		ScaleDownConstraint:        opts.ScaleDownConstraint,
		AllowMockBilling:           opts.AllowMockBilling,
		StoppedDeploymentRetention: opts.StoppedDeploymentRetention,
		SlackApp:                   opts.SlackApp,
		Biller:                     biller,
		PaymentProvider:            p,
	}, nil
}

func (s *Service) Close() error {
	var allErrs error
	for _, p := range s.ProvisionerSet {
		err := p.Close()
		if err != nil {
			allErrs = errors.Join(allErrs, err)
		}
	}

	s.Used.Close()

	err := s.DB.Close()
	if err != nil {
		allErrs = errors.Join(allErrs, err)
	}

	return allErrs
}
