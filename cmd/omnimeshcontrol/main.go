// SPDX-License-Identifier: GPL-3.0-or-later

// Command omnimeshcontrol is the Omnimesh control plane server.
// It connects to an external etcd cluster, wires up all application services, and
// launches the gRPC server for both CLI and agent communication.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	omnimeshv1 "github.com/esachser/omnimeshcontrol/api/gen/omnimesh/v1"
	"github.com/esachser/omnimeshcontrol/internal/adapter/config"
	"github.com/esachser/omnimeshcontrol/internal/adapter/inbound/grpcadapter"
	"github.com/esachser/omnimeshcontrol/internal/adapter/inbound/httpadapter"
	"github.com/esachser/omnimeshcontrol/internal/adapter/outbound/etcddns"
	"github.com/esachser/omnimeshcontrol/internal/adapter/outbound/etcdstore"
	"github.com/esachser/omnimeshcontrol/internal/adapter/outbound/otelmetrics"
	"github.com/esachser/omnimeshcontrol/internal/adapter/outbound/oteltracing"
	"github.com/esachser/omnimeshcontrol/internal/adapter/outbound/spire"
	"github.com/esachser/omnimeshcontrol/internal/adapter/outbound/telemetrycfg"
	"github.com/esachser/omnimeshcontrol/internal/application/authz"
	"github.com/esachser/omnimeshcontrol/internal/application/health"
	"github.com/esachser/omnimeshcontrol/internal/application/namespace"
	"github.com/esachser/omnimeshcontrol/internal/application/node"
	"github.com/esachser/omnimeshcontrol/internal/application/policy"
	"github.com/esachser/omnimeshcontrol/internal/application/route"
	"github.com/esachser/omnimeshcontrol/internal/application/scope"
	"github.com/esachser/omnimeshcontrol/internal/application/service"
	"github.com/esachser/omnimeshcontrol/internal/application/telemetry"
	"github.com/esachser/omnimeshcontrol/internal/domain/model"
	domainservice "github.com/esachser/omnimeshcontrol/internal/domain/service"
	"github.com/esachser/omnimeshcontrol/internal/port/outbound"
	"google.golang.org/grpc"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	if err := run(logger); err != nil {
		logger.Error("fatal error", "error", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// --- Configuration (from env or defaults) ---
	// Settings moved to the adapter config loader (file, then environment). The
	// rest are still read from the environment below (roadmap E16-10).
	appCfg, err := config.Load()
	if err != nil {
		return err
	}

	listenCfg := grpcadapter.ListenConfig{
		ControlAddr: envOrDefault("OMNIMESH_GRPC_ADDR", grpcadapter.DefaultControlAddr),
		AgentAddr:   envOrDefault("OMNIMESH_AGENT_GRPC_ADDR", grpcadapter.DefaultAgentAddr),
	}
	meshCIDR := envOrDefault("OMNIMESH_MESH_CIDR", "100.64.0.0/10")
	namespaceBlockBits := envOrDefault("OMNIMESH_NAMESPACE_BLOCK_BITS", "20")
	dnsZone := envOrDefault("OMNIMESH_DNS_ZONE", "omnimesh.local")

	// --- SPIRE Configuration ---
	spireEnabled := envOrDefault("OMNIMESH_SPIRE_ENABLED", "false") == "true"
	listenCfg.AgentTLS = spireEnabled
	if err := listenCfg.Validate(); err != nil {
		return err
	}
	if listenCfg.ControlExposed() {
		logger.Warn("the admin API accepts connections from other machines, without TLS or authentication: anyone who can reach it can change the mesh",
			"addr", listenCfg.ControlAddr,
			"safeDefault", grpcadapter.DefaultControlAddr,
		)
	}
	defaultSpireServerAddr := "127.0.0.1:8081"
	defaultSpireAgentAddr := "\\spire-agent\\public\\api"
	if os.PathSeparator == '/' {
		defaultSpireAgentAddr = "unix:///tmp/spire-agent/public/api.sock"
	}
	spireServerAddr := envOrDefault("OMNIMESH_SPIRE_SERVER_ADDR", defaultSpireServerAddr)
	spireAgentAddr := envOrDefault("OMNIMESH_SPIRE_AGENT_ADDR", defaultSpireAgentAddr)
	spireTrustDomain := envOrDefault("OMNIMESH_SPIRE_TRUST_DOMAIN", dnsZone)
	spireParentIDs := spire.ParseParentIDs(envOrDefault("OMNIMESH_SPIRE_PARENT_IDS", "spiffe://omnimesh.local/agents/dev-agent"))
	// No built-in default: a guessed selector is a silent point of failure.
	// Each service declares its own selectorSets; these variables are an
	// optional operator-wide fallback.
	rawSpireSelectorSets := os.Getenv("OMNIMESH_SPIRE_SELECTOR_SETS")
	if rawSpireSelectorSets == "" {
		rawSpireSelectorSets = os.Getenv("OMNIMESH_SPIRE_SELECTORS")
	}
	spireSelectorSets := spire.ParseSelectorSets(rawSpireSelectorSets)
	spireCACert := os.Getenv("OMNIMESH_SPIRE_CA_CERT")
	spireClientCert := os.Getenv("OMNIMESH_SPIRE_CERT")
	spireClientKey := os.Getenv("OMNIMESH_SPIRE_KEY")

	// --- Build etcd client config from environment ---
	etcdCfg := etcdstore.EtcdClientConfig{
		Endpoints:          strings.Split(envOrDefault("OMNIMESH_ETCD_ENDPOINTS", "http://localhost:2379"), ","),
		DialTimeout:        mustParseDuration("OMNIMESH_ETCD_DIAL_TIMEOUT", 5*time.Second),
		CACertFile:         os.Getenv("OMNIMESH_ETCD_CA_CERT"),
		CertFile:           os.Getenv("OMNIMESH_ETCD_CERT"),
		KeyFile:            os.Getenv("OMNIMESH_ETCD_KEY"),
		TLSEnabled:         os.Getenv("OMNIMESH_ETCD_TLS") == "true",
		InsecureSkipVerify: os.Getenv("OMNIMESH_ETCD_INSECURE") == "true",
		Username:           os.Getenv("OMNIMESH_ETCD_USERNAME"),
		Password:           os.Getenv("OMNIMESH_ETCD_PASSWORD"),
		KeepAliveTime:      mustParseDuration("OMNIMESH_ETCD_KEEPALIVE", 0),
		KeepAliveTimeout:   mustParseDuration("OMNIMESH_ETCD_KEEPALIVE_TO", 0),
		AutoSyncInterval:   mustParseDuration("OMNIMESH_ETCD_AUTOSYNC", 0),
	}

	// --- Telemetry Configuration & SDK Setup ---
	telCfg, err := telemetrycfg.LoadFromEnv()
	if err != nil {
		return fmt.Errorf("load telemetry config: %w", err)
	}

	metricsRec, err := otelmetrics.NewRecorder(ctx, telCfg, logger.WithGroup("otelmetrics"))
	if err != nil {
		return fmt.Errorf("init metrics recorder: %w", err)
	}
	traceExp, err := oteltracing.NewExporter(ctx, telCfg, logger.WithGroup("oteltracing"))
	if err != nil {
		_ = metricsRec.Shutdown(context.Background())
		return fmt.Errorf("init trace exporter: %w", err)
	}

	// --- Connect to external etcd ---
	logger.Info("connecting to etcd",
		"endpoints", etcdCfg.Endpoints,
		"tls", etcdCfg.TLSEnabled || etcdCfg.CACertFile != "",
		"mtls", etcdCfg.CertFile != "",
		"auth", etcdCfg.Username != "",
	)
	etcdClient, err := etcdstore.NewEtcdClient(etcdCfg)
	if err != nil {
		return fmt.Errorf("connect etcd: %w", err)
	}
	defer etcdClient.Close()
	logger.Info("etcd client ready")

	// --- Wire outbound adapters ---
	resourceStore := etcdstore.NewEtcdResourceStore(etcdClient)
	resourceStore.SetTelemetry(metricsRec, traceExp)

	stateStore, err := etcdstore.NewEtcdStateStore(etcdClient)
	if err != nil {
		return fmt.Errorf("create state store: %w", err)
	}
	defer stateStore.Close()
	stateStore.SetTelemetry(metricsRec, traceExp)

	targetApp := route.NewTargetAppService(resourceStore, logger)

	dnsManager := etcddns.NewEtcdDNSRecordManager(etcdClient, dnsZone)
	routeDistributor := etcdstore.NewEtcdRouteDistributor(stateStore, targetApp, logger.WithGroup("route_dist"))
	routeDistributor.SetTelemetry(metricsRec, traceExp)
	policyStore := etcdstore.NewEtcdTrafficPolicyStore(resourceStore)
	healthStore := etcdstore.NewEtcdEndpointHealthStore(etcdClient)
	healthStore.SetTelemetry(metricsRec, traceExp)
	depStore := etcdstore.NewEtcdDependencyStore(etcdClient)
	depStore.SetTelemetry(metricsRec, traceExp)

	// --- Parse mesh CIDR (divided into blocks for namespaces that don't specify one) ---
	defaultCIDR, err := netip.ParsePrefix(meshCIDR)
	if err != nil {
		return fmt.Errorf("parse default mesh CIDR: %w", err)
	}
	blockBits, err := strconv.Atoi(namespaceBlockBits)
	if err != nil {
		return fmt.Errorf("parse OMNIMESH_NAMESPACE_BLOCK_BITS: %w", err)
	}
	namespaceBlocks, err := domainservice.NewBlockAllocator(defaultCIDR, blockBits)
	if err != nil {
		return fmt.Errorf("configure namespace blocks (OMNIMESH_MESH_CIDR, OMNIMESH_NAMESPACE_BLOCK_BITS): %w", err)
	}

	// --- Wire application services ---
	nsApp := namespace.NewNamespaceAppService(resourceStore, namespaceBlocks, logger)
	nsApp.SetTelemetry(metricsRec, traceExp)

	// --- Initialize SPIRE Identity Manager if enabled ---
	var identityManager outbound.IdentityManager
	if spireEnabled {
		logger.Info("initializing SPIRE identity manager...")
		spireMgr, err := spire.NewIdentityManager(spire.Config{
			ServerAddr:   spireServerAddr,
			AgentAddr:    spireAgentAddr,
			TrustDomain:  spireTrustDomain,
			ParentIDs:    spireParentIDs,
			SelectorSets: spireSelectorSets,
			CACertFile:   spireCACert,
			CertFile:     spireClientCert,
			KeyFile:      spireClientKey,
		}, logger.WithGroup("spire"))
		if err != nil {
			return fmt.Errorf("failed to initialize SPIRE identity manager: %w", err)
		}
		defer spireMgr.Close()
		identityManager = spireMgr
	} else {
		logger.Info("SPIRE identity manager is disabled")
	}

	svcApp := service.NewServiceAppService(service.ServiceAppServiceConfig{
		Resources:   resourceStore,
		State:       stateStore,
		DNS:         dnsManager,
		Identity:    identityManager,
		Namespaces:  nsApp,
		DNSZone:     dnsZone,
		TrustDomain: spireTrustDomain,
		Logger:      logger,
		Metrics:     metricsRec,
		Tracer:      traceExp,
	})

	// NodeLivenessTracker backed by etcd leases
	nodeTracker, err := etcdstore.NewNodeLivenessTracker(etcdClient, 30, logger)
	if err != nil {
		return fmt.Errorf("create node tracker: %w", err)
	}
	defer nodeTracker.Close()
	nodeTracker.SetTelemetry(metricsRec, traceExp)

	routeApp := route.NewRouteAppService(resourceStore, stateStore, targetApp, logger)
	routeApp.SetTelemetry(metricsRec, traceExp)
	nodeApp := node.NewNodeAppService(stateStore, nodeTracker, routeApp, logger)
	nodeApp.SetTelemetry(metricsRec, traceExp)

	validator := domainservice.NewPolicyValidator()
	policyApp := policy.NewTrafficPolicyAppService(policyStore, resourceStore, validator, logger)
	policyApp.SetTelemetry(metricsRec, traceExp)

	healthApp := health.NewHealthAppService(healthStore, nodeTracker, logger)
	healthApp.SetTelemetry(metricsRec, traceExp)

	authzEvaluator := domainservice.NewAuthzEvaluator()
	authzApp := authz.NewAuthzAppService(resourceStore, depStore, authzEvaluator, logger)
	authzApp.SetTelemetry(metricsRec, traceExp)

	scopeApp := scope.NewAgentScopeAppService(
		resourceStore,
		stateStore,
		policyStore,
		healthStore,
		depStore,
		routeDistributor,
		targetApp,
		authzApp,
		nsApp,
		logger.WithGroup("scope_app"),
	)
	scopeApp.SetTelemetry(metricsRec, traceExp)

	telemetryApp := telemetry.NewTelemetryService(telemetry.Config{
		Telemetry:   telCfg,
		Metrics:     metricsRec,
		Tracer:      traceExp,
		Shutdowns:   []outbound.TelemetryShutdown{metricsRec, traceExp},
		NodeTracker: nodeTracker,
		StateStore:  stateStore,
		Logger:      logger.WithGroup("telemetry"),
	})

	// --- gRPC Servers Setup ---
	controlServer := grpcadapter.NewControlPlaneServer(svcApp, nsApp, targetApp, policyApp, authzApp, logger)
	controlServer.SetTelemetry(metricsRec, traceExp)
	agentServer := grpcadapter.NewAgentServer(nodeApp, healthApp, scopeApp, routeApp, logger)
	agentServer.SetTelemetry(metricsRec, traceExp)
	if spireEnabled {
		// SPIRE decides which machine gets which node SVID; this checks each agent
		// presents the one of the node it registers as.
		nodeIdentity, err := model.NewNodeIdentity(appCfg.NodeIdentity.SPIFFEIDTemplate, spireTrustDomain)
		if err != nil {
			return fmt.Errorf("node identity: %w", err)
		}
		agentServer.RequireNodeIdentity(nodeIdentity)
		logger.Info("agents must present their node SPIFFE ID", "template", nodeIdentity.Template(), "trustDomain", spireTrustDomain)
	}

	routeApp.SetScopeDistributor(agentServer)
	routeApp.SetNodeTracker(nodeTracker)
	routeDistributor.SetScopeDistributor(agentServer)

	nodeUpdates := node.NewNodeUpdateService(stateStore, agentServer, logger.WithGroup("node_updates"))
	routeDistributor.SetNodeDrainChecker(nodeUpdates)

	go func() {
		if err := nodeUpdates.Run(ctx); err != nil {
			logger.Warn("node updates stopped", "error", err)
		}
	}()

	namespaceUpdates := namespace.NewNamespaceUpdateService(resourceStore, agentServer, logger.WithGroup("namespace_updates"))
	go func() {
		if err := namespaceUpdates.Run(ctx); err != nil {
			logger.Warn("namespace updates stopped", "error", err)
		}
	}()

	policyUpdates := policy.NewTrafficPolicyUpdateService(policyStore, agentServer, logger.WithGroup("policy_updates"))
	go func() {
		if err := policyUpdates.Run(ctx); err != nil {
			logger.Warn("traffic policy updates stopped", "error", err)
		}
	}()

	serviceUpdates := service.NewServiceUpdateService(resourceStore, stateStore, agentServer, logger.WithGroup("service_updates"))
	go func() {
		if err := serviceUpdates.Run(ctx); err != nil {
			logger.Warn("service updates stopped", "error", err)
		}
	}()

	healthUpdates := health.NewHealthUpdateService(healthStore, agentServer, logger.WithGroup("health_updates"))
	go func() {
		if err := healthUpdates.Run(ctx); err != nil {
			logger.Warn("health updates stopped", "error", err)
		}
	}()

	authzUpdates := authz.NewAuthzPolicyUpdateService(resourceStore, agentServer, logger.WithGroup("authz_updates"))
	go func() {
		if err := authzUpdates.Run(ctx); err != nil {
			logger.Warn("authz policy updates stopped", "error", err)
		}
	}()

	go func() {
		if err := routeDistributor.Run(ctx); err != nil {
			logger.Warn("route distributor stopped", "error", err)
		}
	}()

	metricsCollector := etcdstore.NewMetricsCollector(
		etcdClient,
		defaultCIDR,
		telCfg.Metrics.ExportInterval,
		metricsRec,
		logger.WithGroup("etcd_metrics"),
	)
	go metricsCollector.Run(ctx)

	var obsServer *httpadapter.ObservabilityServer
	if telCfg.Metrics.Enabled {
		obsServer = httpadapter.NewObservabilityServer(
			telCfg.Metrics.Endpoint,
			metricsRec.Handler(),
			telemetryApp,
			logger.WithGroup("observability_http"),
		)
		go func() {
			if err := obsServer.Start(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				logger.Error("observability HTTP server failed", "error", err)
			}
		}()
	}

	unaryInterceptor := grpcadapter.UnaryServerInterceptor(metricsRec, traceExp)
	streamInterceptor := grpcadapter.StreamServerInterceptor(metricsRec, traceExp)

	// 1. Control Plane Server (CLI / REST Gateway)
	controlLis, err := net.Listen("tcp", listenCfg.ControlAddr)
	if err != nil {
		return fmt.Errorf("listen control plane %s: %w", listenCfg.ControlAddr, err)
	}
	controlGrpcServer := grpc.NewServer(
		grpc.ChainUnaryInterceptor(unaryInterceptor),
		grpc.ChainStreamInterceptor(streamInterceptor),
	)
	omnimeshv1.RegisterControlPlaneServiceServer(controlGrpcServer, controlServer)

	// 2. Agent Server (Sidecars / Proxies)
	var agentGrpcServer *grpc.Server
	if listenCfg.SharedListener() {
		// Single listener mode: register AgentService on controlGrpcServer
		omnimeshv1.RegisterAgentServiceServer(controlGrpcServer, agentServer)
	} else {
		agentServerOpts := []grpc.ServerOption{
			grpc.ChainUnaryInterceptor(unaryInterceptor),
			grpc.ChainStreamInterceptor(streamInterceptor),
		}
		if spireEnabled {
			logger.Info("configuring SPIRE mTLS for Agent gRPC server", "agentAddr", spireAgentAddr, "trustDomain", spireTrustDomain)
			agentCreds, agentSource, err := spire.NewServerCredentials(ctx, spireAgentAddr, spireTrustDomain)
			if err != nil {
				return fmt.Errorf("failed to create SPIRE server credentials for agent server: %w", err)
			}
			defer agentSource.Close()
			agentServerOpts = append(agentServerOpts, grpc.Creds(agentCreds))
			logger.Info("SPIRE mTLS enabled for Agent gRPC server (requires server & client SVIDs)")
		} else {
			logger.Info("Agent gRPC server running without mTLS (SPIRE disabled)")
		}

		agentLis, err := net.Listen("tcp", listenCfg.AgentAddr)
		if err != nil {
			return fmt.Errorf("listen agent server %s: %w", listenCfg.AgentAddr, err)
		}

		agentGrpcServer = grpc.NewServer(agentServerOpts...)
		omnimeshv1.RegisterAgentServiceServer(agentGrpcServer, agentServer)

		go func() {
			logger.Info("Agent gRPC server starting", "addr", listenCfg.AgentAddr, "spireMTLS", spireEnabled)
			if err := agentGrpcServer.Serve(agentLis); err != nil {
				logger.Error("Agent gRPC server failed", "error", err)
			}
		}()
	}

	logger.Info("ControlPlane gRPC server starting", "addr", listenCfg.ControlAddr)

	// Graceful shutdown.
	go func() {
		<-ctx.Done()
		logger.Info("shutting down gRPC servers...")
		ctxEnd, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		done := make(chan struct{})
		go func() {
			controlGrpcServer.GracefulStop()
			if agentGrpcServer != nil {
				agentGrpcServer.GracefulStop()
			}
			close(done)
		}()

		select {
		case <-done:
		case <-ctxEnd.Done():
			controlGrpcServer.Stop()
			if agentGrpcServer != nil {
				agentGrpcServer.Stop()
			}
		}

		if obsServer != nil {
			if err := obsServer.Shutdown(ctxEnd); err != nil {
				logger.Warn("observability HTTP server shutdown error", "error", err)
			}
		}
		if err := telemetryApp.Shutdown(ctxEnd); err != nil {
			logger.Warn("telemetry shutdown error", "error", err)
		}

		logger.Info("gRPC servers stopped")
	}()

	if err := controlGrpcServer.Serve(controlLis); err != nil {
		return fmt.Errorf("control plane grpc serve: %w", err)
	}

	logger.Info("server stopped")
	return nil
}

func envOrDefault(key, defaultVal string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return defaultVal
}

// mustParseDuration reads a duration from an env var. If the variable is unset
// or empty the provided default is returned. If the value cannot be parsed,
// the program logs a warning and falls back to the default.
func mustParseDuration(key string, defaultVal time.Duration) time.Duration {
	v := os.Getenv(key)
	if v == "" {
		return defaultVal
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		slog.Warn("invalid duration env var, using default",
			"key", key, "value", v, "default", defaultVal, "error", err)
		return defaultVal
	}
	return d
}
