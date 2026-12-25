package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/slipramp/slipramp/internal/api/handler"
	"github.com/slipramp/slipramp/internal/artifact"
	"github.com/slipramp/slipramp/internal/catalog"
	"github.com/slipramp/slipramp/internal/cluster"
	"github.com/slipramp/slipramp/internal/controllercommand"
	"github.com/slipramp/slipramp/internal/controlleridentity"
	"github.com/slipramp/slipramp/internal/gate"
	"github.com/slipramp/slipramp/internal/gittrigger"
	"github.com/slipramp/slipramp/internal/health"
	"github.com/slipramp/slipramp/internal/inbox"
	"github.com/slipramp/slipramp/internal/maintenance"
	"github.com/slipramp/slipramp/internal/mcpserver"
	"github.com/slipramp/slipramp/internal/metricsserver"
	"github.com/slipramp/slipramp/internal/notification"
	"github.com/slipramp/slipramp/internal/placement"
	"github.com/slipramp/slipramp/internal/productauth"
	"github.com/slipramp/slipramp/internal/promotion"
	"github.com/slipramp/slipramp/internal/promotion/preparation"
	"github.com/slipramp/slipramp/internal/promotion/projection"
	"github.com/slipramp/slipramp/internal/prpreview"
	"github.com/slipramp/slipramp/internal/readiness"
	"github.com/slipramp/slipramp/internal/repository"
	"github.com/slipramp/slipramp/internal/run"
	"github.com/slipramp/slipramp/internal/scheduletrigger"
	"github.com/slipramp/slipramp/internal/telemetry"
)

const (
	readHeaderTimeout = 5 * time.Second
	idleTimeout       = 1 * time.Minute
	maxHeaderBytes    = 1 << 20
)

type Server struct {
	address              string
	shutdownTimeout      time.Duration
	logger               *slog.Logger
	httpServer           *http.Server
	persistence          *persistence
	workers              []serverWorker
	promotionBranchDrift *projection.BranchDriftService
	telemetry            *telemetry.Telemetry
}

func New(ctx context.Context, cfg Config, logger *slog.Logger, serviceVersion string) (*Server, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}

	if logger == nil {
		return nil, errors.New("logger is required")
	}

	persistence, err := openPersistence(ctx, cfg)
	if err != nil {
		return nil, err
	}
	gateEvaluatorProcessID := uuid.New()
	metrics, err := telemetry.New(ctx, telemetry.Config{
		ServiceVersion: serviceVersion,
		Source:         persistence.database.MetricsSnapshotSource(gateEvaluatorProcessID),
		Logger:         logger,
	})
	if err != nil {
		persistence.Close()

		return nil, fmt.Errorf("initialize telemetry: %w", err)
	}
	closeInitialization := func() {
		_ = metrics.Shutdown(context.Background())
		persistence.Close()
	}

	clusters := cluster.NewService(persistence.database)
	identities := controlleridentity.NewService(persistence.database)
	catalogs := catalog.NewService(persistence.database, cfg.Placements, cfg.GateSources)
	gateEvaluations, err := gate.NewEvaluationCoordinator(
		persistence.database,
		cfg.GateSources,
		gateEvaluatorProcessID,
		logger,
		metrics,
	)
	if err != nil {
		closeInitialization()
		return nil, fmt.Errorf("initialize Gate evaluation: %w", err)
	}
	healthStore, err := persistence.database.HealthStore(cfg.KargoIntegrations)
	if err != nil {
		closeInitialization()
		return nil, fmt.Errorf("initialize Health store: %w", err)
	}
	prometheusSources := gateEvaluations.PrometheusSources()
	workloadHealth := health.NewService(healthStore, prometheusSources, logger, metrics)
	gitFetcher := repository.NewGitFetcher(cfg.RepositoryRefreshCredentials)
	repositoryRefresher := repository.NewRefresher(
		persistence.database,
		gitFetcher,
		cfg.Placements,
		cfg.RepositoryRefreshInterval,
		cfg.RepositoryFetchTimeout,
		logger,
		repository.WithGateSources(cfg.GateSources),
		repository.WithRefreshObserver(metrics),
		repository.WithCatalogActivationNotifier(func() {
			gateEvaluations.Notify()
			workloadHealth.Notify()
		}),
	)
	repositories := repository.NewService(
		persistence.database,
		cfg.RepositoryRefreshCredentials,
		repository.WithRefresher(repositoryRefresher),
		repository.WithConnectionTester(
			repository.NewGitConnectionTester(cfg.RepositoryRefreshCredentials),
			cfg.RepositoryFetchTimeout,
		),
	)
	notificationService, err := notification.NewService(cfg.Notifications, persistence.database)
	if err != nil {
		closeInitialization()

		return nil, fmt.Errorf("initialize notifications: %w", err)
	}
	controllerCommandWakeups := controllercommand.NewWakeups()
	runs := run.NewService(run.Dependencies{
		Creation:               persistence.database,
		History:                persistence.database,
		Scheduling:             persistence.database,
		Gates:                  persistence.database,
		Assignments:            persistence.database,
		Cancellations:          persistence.database,
		Reviews:                persistence.database,
		Observations:           persistence.database,
		ControllerCommands:     controllerCommandWakeups,
		GateEvaluations:        gateEvaluations,
		GateEvaluatorProcessID: gateEvaluatorProcessID,
		Repositories:           repositories,
		Catalogs:               catalogs,
		Placements:             cfg.Placements,
		Notifications:          notificationService,
	})
	artifacts := artifact.NewService(artifact.Dependencies{
		Runs:           persistence.database,
		Artifacts:      persistence.database,
		LogChunks:      persistence.database,
		Contents:       persistence.artifactContents,
		ReportObserver: metrics,
		TokenKey:       []byte(cfg.ArtifactTokenSecret),
	})
	provider, err := productauth.DiscoverOIDCProvider(ctx, cfg.ProductAuthentication.OIDC)
	if err != nil {
		closeInitialization()

		return nil, err
	}

	productAuthenticationService, err := productauth.NewService(
		persistence.database,
		provider,
		cfg.ProductAuthentication,
	)
	if err != nil {
		closeInitialization()

		return nil, fmt.Errorf("initialize product authentication: %w", err)
	}
	oauthTokenVerifier, err := mcpserver.DiscoverOAuthAccessTokenVerifier(ctx, cfg.MCP.OAuth)
	if err != nil {
		closeInitialization()

		return nil, fmt.Errorf("initialize MCP OAuth: %w", err)
	}
	commitHistoryIndexer := repository.NewCommitHistoryIndexer(
		persistence.database,
		repository.NewGitCommitHistoryFetcher(cfg.RepositoryRefreshCredentials),
		repository.DefaultCommitHistoryIndexInterval,
		cfg.RepositoryFetchTimeout,
		logger,
	)
	gitTriggerDispatcher := gittrigger.NewDispatcher(
		persistence.database,
		runs,
		gittrigger.DefaultDispatchInterval,
		logger,
		gittrigger.WithDeliveryObserver(metrics),
	)
	scheduleTriggerScheduler := scheduletrigger.NewScheduler(
		persistence.database,
		runs,
		scheduletrigger.DefaultEvaluationInterval,
		logger,
	)
	artifactReconciler := artifact.NewReconciler(
		persistence.database,
		persistence.artifactContents,
		cfg.ArtifactRetentionPeriod,
		cfg.ArtifactOrphanGracePeriod,
		artifact.WithReconciliationObserver(metrics),
	)
	readinessService := readiness.NewService(persistence.database, persistence.artifactContents)
	promotionStages := promotion.NewStageService(
		cfg.KargoIntegrations,
		repositories,
		persistence.database,
		workloadHealth.Notify,
	)
	promotionRequests := promotion.NewRequestService(
		cfg.KargoIntegrations,
		persistence.database,
		gateEvaluatorProcessID,
		gateEvaluations,
	)
	promotionCreations := promotion.NewCreationService(cfg.KargoIntegrations, persistence.database, gateEvaluations)
	promotionDispatches := promotion.NewCreationDispatchService(persistence.database, gateEvaluatorProcessID)
	promotionReconciliations := promotion.NewReconciliationService(persistence.database)
	placementPreflights := placement.NewPreflightService(cfg.Placements, clusters, persistence.database)
	promotionCancellations := promotion.NewCancellationService(persistence.database, controllerCommandWakeups.Notify)
	controllerCommands := controllercommand.NewScheduler(
		runs,
		placementPreflights,
		promotionDispatches,
		promotionReconciliations,
		promotionCancellations,
	)
	promotionReviews := promotion.NewReviewService(
		cfg.KargoIntegrations, persistence.database, gateEvaluatorProcessID, gateEvaluations,
	)
	promotionProjects := projection.NewProjectService(cfg.KargoIntegrations, persistence.database)
	promotionBranchDrift := projection.NewBranchDriftService(
		cfg.KargoIntegrations,
		persistence.database,
		repository.NewGitBranchScanner(cfg.RepositoryRefreshCredentials),
		cfg.RepositoryRefreshInterval,
		cfg.RepositoryFetchTimeout,
		logger,
	)
	promotionCandidateBranches := promotion.NewCandidateBranchService(
		cfg.KargoIntegrations,
		persistence.database,
		repository.NewGitCandidateBranchRemote(cfg.RepositoryRefreshCredentials),
		cfg.RepositoryFetchTimeout,
		logger,
	)
	inboxService := inbox.NewService(inbox.Dependencies{
		State:            persistence.database,
		Acknowledgements: persistence.database,
		Promotions:       promotionReviews,
	})
	notificationRetention := notification.NewRetentionReconciler(
		persistence.database,
		cfg.Notifications.RetentionPeriod,
	)
	notificationDispatcher := notification.NewDispatcher(
		cfg.Notifications,
		persistence.database,
		notification.DefaultDispatchInterval,
		logger,
		notification.WithDeliveryObserver(metrics),
	)
	maintenanceJobs := []maintenance.Job{
		{
			Name:       "gate_observation_retention",
			Interval:   gate.DefaultObservationCleanupInterval,
			Timeout:    maintenance.DefaultJobTimeout,
			RunOnStart: true,
			Run: func(ctx context.Context) error {
				cutoff := time.Now().UTC().Add(-gate.DefaultInactiveObservationRetention)
				_, err := persistence.database.DeleteInactiveGateObservations(ctx, cutoff)
				return err
			},
		},
		{
			Name:       "artifact_retention",
			Interval:   cfg.ArtifactReconcileInterval,
			Timeout:    maintenance.DefaultJobTimeout,
			RunOnStart: true,
			Run: func(ctx context.Context) error {
				_, err := artifactReconciler.Reconcile(ctx)
				return err
			},
		},
		{
			Name:       "notification_retention",
			Interval:   notification.DefaultRetentionInterval,
			Timeout:    maintenance.DefaultJobTimeout,
			RunOnStart: true,
			Run: func(ctx context.Context) error {
				_, err := notificationRetention.Reconcile(ctx)
				return err
			},
		},
	}
	var promotionPreparations *preparation.PreparationCoordinator
	if len(cfg.KargoIntegrations) > 0 {
		promotionPreparations = preparation.NewPreparationCoordinator(
			cfg.KargoIntegrations,
			repositories,
			catalogs,
			runs,
			artifacts,
			notificationService,
			persistence.database,
			preparation.DefaultPreparationInterval,
			logger,
		)
		promotionExpirations := promotion.NewExpirationReconciler(persistence.database)
		maintenanceJobs = append(maintenanceJobs, maintenance.Job{
			Name:       "promotion_expiration",
			Interval:   promotion.DefaultExpirationInterval,
			Timeout:    maintenance.DefaultJobTimeout,
			RunOnStart: true,
			Run: func(ctx context.Context) error {
				_, err := promotionExpirations.Expire(ctx)
				return err
			},
		})
	}
	if cfg.KargoIntegrations.CandidateBranchCleanupEnabled() {
		maintenanceJobs = append(maintenanceJobs, maintenance.Job{
			Name:       "promotion_candidate_branch_cleanup",
			Interval:   cfg.RepositoryRefreshInterval,
			Timeout:    maintenance.DefaultJobTimeout,
			RunOnStart: true,
			Run: func(ctx context.Context) error {
				_, err := promotionCandidateBranches.Refresh(ctx)
				return err
			},
		})
	}
	maintenanceCoordinator, err := maintenance.NewCoordinator(logger, maintenanceJobs...)
	if err != nil {
		closeInitialization()

		return nil, fmt.Errorf("initialize maintenance: %w", err)
	}
	metricsServer := metricsserver.New(
		cfg.MetricsAddress,
		metrics.Handler(),
		logger.With("component", "server_metrics"),
	)
	windowCoordinator := gate.NewWindowCoordinator(persistence.database, logger)
	workers := []serverWorker{
		newServerWorker("Gate windows", windowCoordinator.Run),
		newServerWorker("repository refresh", repositoryRefresher.Run),
		newServerWorker("commit-history indexing", commitHistoryIndexer.Run),
		newServerWorker("git-trigger dispatch", gitTriggerDispatcher.Run),
		newServerWorker("schedule evaluation", scheduleTriggerScheduler.Run),
		newServerWorker("notification dispatch", notificationDispatcher.Run),
		newServerWorker("metrics snapshots", metrics.RunSnapshotWorker),
		newServerWorker("maintenance", maintenanceCoordinator.Run),
		newServerWorker("promotion branch-drift refresh", promotionBranchDrift.Run),
		{
			name: "metrics server",
			run:  metricsServer.Run,
		},
	}
	if len(cfg.GateSources) > 0 {
		workers = append(workers, newServerWorker("Gate evaluation", gateEvaluations.Run))
	}
	if len(prometheusSources) > 0 {
		workers = append(workers, newServerWorker("workload health", workloadHealth.Run))
	}
	if promotionPreparations != nil {
		workers = append(workers, newServerWorker("promotion preparation", promotionPreparations.Run))
	}
	httpHandler := handler.NewHTTP(
		handler.Dependencies{
			ServiceVersion:           serviceVersion,
			Clusters:                 clusters,
			Placements:               placement.NewInventoryService(cfg.Placements, clusters, persistence.database),
			PlacementPreflights:      placementPreflights,
			ControllerIdentities:     identities,
			ControllerCommands:       controllerCommands,
			ControllerCommandWakeups: controllerCommandWakeups,
			Repositories:             repositories,
			GitTriggerDeliveries:     persistence.database,
			Commits:                  persistence.database,
			Catalogs:                 catalogs,
			Health:                   workloadHealth,
			Search:                   persistence.database,
			Inbox:                    inboxService,
			Notifications:            notificationService,
			Runs:                     runs,
			GateSources:              cfg.GateSources,
			GateScopes:               persistence.database,
			WindowWake:               windowCoordinator,
			GateOverrides:            persistence.database,
			GateEvaluatorProcessID:   gateEvaluatorProcessID,
			Artifacts:                artifacts,
			PromotionRequests:        promotionRequests,
			PromotionCreations:       promotionCreations,
			PromotionDispatches:      promotionDispatches,
			PromotionReconciliations: promotionReconciliations,
			PromotionCancellations:   promotionCancellations,
			PromotionStages:          promotionStages,
			PromotionReviews:         promotionReviews,
			PromotionProjects:        promotionProjects,
			PromotionBranchDrift:     promotionBranchDrift,
			KargoIntegrations:        cfg.KargoIntegrations,
			Readiness:                readinessService,
			ProductAuthentication:    productAuthenticationService,
		},
		handler.HTTPOptions{
			ControllerEnrollmentTokens: cfg.ControllerEnrollmentTokens,
			Logger:                     logger,
			TrustedProxyHops:           cfg.TrustedProxyHops,
		},
	)
	mcpHandler, err := mcpserver.NewHTTP(
		mcpserver.Dependencies{
			Stages:                 promotionProjects,
			Promotions:             promotionReviews,
			Gates:                  persistence.database,
			GateSources:            cfg.GateSources,
			GateEvaluatorProcessID: gateEvaluatorProcessID,
			WindowWake:             windowCoordinator,
			Authentication:         productAuthenticationService,
			Catalogs:               catalogs,
			Runs:                   runs,
			Artifacts:              artifacts,
			OAuthAccessTokens:      oauthTokenVerifier,
			ToolCallObserver:       metrics,
		},
		mcpserver.Options{
			ServiceVersion: serviceVersion,
			Logger:         logger,
			OAuth:          cfg.MCP.OAuth,
		},
	)
	if err != nil {
		closeInitialization()

		return nil, fmt.Errorf("initialize MCP server: %w", err)
	}

	rootHandler := http.NewServeMux()
	if cfg.GitHubApp != nil {
		previews, err := prpreview.New(*cfg.GitHubApp, persistence.database, runs, gitFetcher, cfg.RepositoryFetchTimeout, logger)
		if err != nil {
			closeInitialization()
			return nil, fmt.Errorf("initialize GitHub previews: %w", err)
		}
		workers = append(workers, newServerWorker("GitHub pull request previews", previews.Run))
		rootHandler.Handle("POST /api/v1/webhooks/github", previews)
	}
	rootHandler.Handle("/mcp", mcpHandler)
	if cfg.MCP.OAuth.Enabled() {
		rootHandler.Handle(
			mcpserver.ProtectedResourceMetadataPath(cfg.MCP.OAuth.Resource),
			mcpserver.ProtectedResourceMetadataHandler(cfg.MCP.OAuth),
		)
	}
	rootHandler.Handle("/", httpHandler)

	server := newServer(cfg, logger, metrics.InstrumentHTTP(rootHandler))
	server.persistence = persistence
	server.workers = workers
	server.promotionBranchDrift = promotionBranchDrift
	server.telemetry = metrics

	return server, nil
}

func newServer(cfg Config, logger *slog.Logger, handler http.Handler) *Server {
	return &Server{
		address:         cfg.Address,
		shutdownTimeout: cfg.ShutdownTimeout,
		logger:          logger.With("component", "server"),
		httpServer: &http.Server{
			Handler:           handler,
			ReadHeaderTimeout: readHeaderTimeout,
			IdleTimeout:       idleTimeout,
			MaxHeaderBytes:    maxHeaderBytes,
		},
	}
}

func (s *Server) Close() {
	if s.promotionBranchDrift != nil {
		if err := s.promotionBranchDrift.Close(); err != nil {
			s.logger.Warn("clean branch drift cache", "error", err)
		}
	}
	if err := s.shutdownTelemetry(); err != nil {
		s.logger.Warn("shut down telemetry", "error", err)
	}
	s.persistence.Close()
}

func (s *Server) Run(ctx context.Context) error {
	var listenConfig net.ListenConfig

	listener, err := listenConfig.Listen(ctx, "tcp", s.address)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", s.address, err)
	}

	return s.serveWithWorkers(ctx, listener)
}

func (s *Server) serveWithWorkers(ctx context.Context, listener net.Listener) error {
	runContext, stop := context.WithCancelCause(ctx)
	defer stop(nil)

	var workers sync.WaitGroup
	for _, worker := range s.workers {
		workers.Go(func() {
			runServerWorker(runContext, stop, worker)
		})
	}

	serveErr := s.serve(runContext, listener)
	if serveErr != nil {
		stop(serveErr)
	} else {
		stop(nil)
	}
	workers.Wait()
	if serveErr == nil {
		if workerErr, ok := errors.AsType[*serverWorkerError](context.Cause(runContext)); ok {
			serveErr = workerErr
		}
	}
	telemetryErr := s.shutdownTelemetry()

	return errors.Join(serveErr, telemetryErr)
}

func (s *Server) shutdownTelemetry() error {
	if s.telemetry == nil {
		return nil
	}

	shutdownContext, cancel := context.WithTimeout(context.Background(), s.shutdownTimeout)
	defer cancel()

	if err := s.telemetry.Shutdown(shutdownContext); err != nil {
		return fmt.Errorf("shut down telemetry: %w", err)
	}

	return nil
}

func (s *Server) serve(ctx context.Context, listener net.Listener) error {
	lifecycleContext, stop := context.WithCancel(ctx)
	defer stop()
	s.httpServer.BaseContext = func(net.Listener) context.Context {
		return lifecycleContext
	}

	shutdownResult := make(chan error, 1)

	go func() {
		<-lifecycleContext.Done()

		if ctx.Err() == nil {
			shutdownResult <- nil
			return
		}

		shutdownResult <- s.shutdown(ctx)
	}()

	s.logger.Info("server listening", "address", listener.Addr().String())

	serveError := s.httpServer.Serve(listener)
	stop()

	if err := <-shutdownResult; err != nil {
		return err
	}

	if err := normalizeServeError(serveError); err != nil {
		return err
	}

	s.logger.Info("server stopped")

	return nil
}

func (s *Server) shutdown(ctx context.Context) error {
	shutdownContext, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.shutdownTimeout)
	defer cancel()

	if err := s.httpServer.Shutdown(shutdownContext); err != nil {
		if closeErr := s.httpServer.Close(); closeErr != nil {
			s.logger.Error("force server shutdown", "error", closeErr)
		}

		return fmt.Errorf("gracefully shut down server: %w", err)
	}

	return nil
}

func normalizeServeError(err error) error {
	if err == nil || errors.Is(err, http.ErrServerClosed) {
		return nil
	}

	return fmt.Errorf("serve HTTP: %w", err)
}
