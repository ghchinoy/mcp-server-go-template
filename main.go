package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/ghchinoy/mcpkit/netsec"
	"github.com/ghchinoy/mcpkit/telemetry"
	"github.com/ghchinoy/mcpkit/transport"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/spf13/cobra"
)

var (
	port        = "8080"
	serverName  = "mcp-server-go-template"
	requireAuth = true
)

func buildHTTPMux(mcpServer *mcp.Server, authServer *AuthServer, enforceAuth bool, logger *slog.Logger) *http.ServeMux {
	return buildHTTPMuxWithOptions(mcpServer, authServer, enforceAuth, logger, netsec.DefaultRateLimiters(), nil, 0)
}

func buildHTTPMuxWithOptions(
	mcpServer *mcp.Server,
	authServer *AuthServer,
	enforceAuth bool,
	logger *slog.Logger,
	limiters *netsec.RateLimiters,
	hooks *telemetry.ServerHooks,
	trustedProxyHops int,
) *http.ServeMux {
	if logger == nil {
		logger = slog.Default()
	}
	if limiters == nil {
		limiters = netsec.DefaultRateLimiters()
	}

	mcpMultiplexer := transport.NewMultiplexer(
		func(_ *http.Request) *mcp.Server { return mcpServer },
		&transport.MultiplexerOptions{
			Logger:           logger,
			TrustedProxyHops: trustedProxyHops,
		},
	)

	rateLimitOpts := []netsec.RateLimitOption{
		netsec.WithTrustedProxyHops(trustedProxyHops),
		netsec.WithOnRateLimited(func(r *http.Request, bucket, _ string) {
			telemetry.RequestLogger(r,
				telemetry.WithBaseLogger(logger),
				telemetry.WithTrustedProxyHops(trustedProxyHops),
			).Warn("rate limit exceeded",
				"event", "rate_limited",
				"bucket", bucket,
			)
		}),
	}

	mux := http.NewServeMux()

	// Liveness & health check
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprintln(w, "ok")
	})

	// OAuth 2.1 Metadata & Registration (RFC 9728, RFC 8414, RFC 7591, RFC 7636)
	mux.HandleFunc(protectedResourcePath, authServer.HandleProtectedResourceMetadata)
	mux.HandleFunc(protectedResourcePath+"/mcp", authServer.HandleProtectedResourceMetadata)
	mux.HandleFunc(protectedResourcePath+"/sse", authServer.HandleProtectedResourceMetadata)
	mux.HandleFunc(authServerMetadataPath, authServer.HandleAuthServerMetadata)
	mux.Handle("/api/oauth/register",
		limiters.DCR.Middleware("dcr", 60, rateLimitOpts...)(
			netsec.MaxBodyBytes(netsec.DefaultMaxOAuthRequestBodyBytes)(
				http.HandlerFunc(authServer.HandleClientRegistration),
			),
		),
	)
	mux.Handle("/authorize",
		limiters.OAuth.Middleware("oauth", 5, rateLimitOpts...)(
			http.HandlerFunc(authServer.HandleAuthorize),
		),
	)
	mux.Handle("/api/oauth/token",
		limiters.OAuth.Middleware("oauth", 5, rateLimitOpts...)(
			netsec.MaxBodyBytes(netsec.DefaultMaxOAuthRequestBodyBytes)(
				http.HandlerFunc(authServer.HandleTokenExchange),
			),
		),
	)

	// MCP Ingress endpoints (/mcp canonical, /sse legacy alias, /{$} exact root probe)
	var mcpHandler http.Handler = mcpMultiplexer
	if enforceAuth {
		mcpHandler = authServer.RequireBearer(mcpHandler)
	}
	mcpHandler = netsec.PrivateNoStoreMiddleware()(mcpHandler)
	mcpHandler = netsec.MaxBodyBytes(netsec.DefaultMaxMCPRequestBodyBytes)(mcpHandler)
	mcpHandler = limiters.MCP.Middleware("mcp", 5, rateLimitOpts...)(mcpHandler)
	mcpHandler = http.NewCrossOriginProtection().Handler(mcpHandler)
	if hooks != nil && hooks.HTTPMiddleware != nil {
		mcpHandler = hooks.HTTPMiddleware(mcpHandler)
	}

	mux.Handle("/mcp", mcpHandler)
	mux.Handle("/sse", mcpHandler)
	mux.Handle("/{$}", mcpHandler)

	return mux
}

func newHTTPServer(addr string, handler http.Handler) *http.Server {
	return transport.NewHTTPServer(addr, handler)
}

func main() {
	if len(os.Args) > 1 && (os.Args[1] == "token" || os.Args[1] == "--help" || os.Args[1] == "-h") {
		executeCLI()
		return
	}

	logger := telemetry.NewLogger()
	slog.SetDefault(logger)

	hops, err := netsec.ParseTrustedProxyHops(os.Getenv("TRUSTED_PROXY_HOPS"))
	if err != nil {
		logger.Error("invalid configuration", "error", err)
		os.Exit(1)
	}
	if err := validateProductionSigningKey(); err != nil {
		logger.Error("invalid production signing key configuration", "error", err)
		os.Exit(1)
	}

	if envPort := os.Getenv("PORT"); envPort != "" {
		port = envPort
	}
	if os.Getenv("DISABLE_AUTH") == "true" {
		requireAuth = false
		logger.Warn("running with authentication DISABLED (DISABLE_AUTH=true); do not expose to public ingress")
	}

	mcpServer := NewMCPServer(logger)
	authServer := NewAuthServer(serverName, logger)
	authServer.SetTrustedProxyHops(hops)
	mux := buildHTTPMuxWithOptions(mcpServer, authServer, requireAuth, logger, netsec.DefaultRateLimiters(), nil, hops)
	server := newHTTPServer(":"+port, mux)

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)

	go func() {
		logger.Info("server listening",
			"name", serverName,
			"version", serverVersion,
			"trusted_proxy_hops", hops,
			"url", "http://localhost:"+port,
			"mcp_endpoint", "http://localhost:"+port+"/mcp",
			"sse_endpoint", "http://localhost:"+port+"/sse",
			"oauth_metadata", "http://localhost:"+port+protectedResourcePath,
			"healthz", "http://localhost:"+port+"/healthz",
		)

		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logger.Error("server failed to start", "error", err)
			os.Exit(1)
		}
	}()

	<-stop
	logger.Info("shutting down server gracefully")

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := server.Shutdown(ctx); err != nil {
		logger.Error("server forced to shutdown", "error", err)
		os.Exit(1)
	}

	logger.Info("server exited cleanly")
}

func executeCLI() {
	var extraScopes []string

	rootCmd := &cobra.Command{
		Use:   "mcp-server",
		Short: "CLI helper for mcp-server-go-template",
	}

	tokenCmd := &cobra.Command{
		Use:   "token <user-id>",
		Short: "Generate a stateless Bearer JWT for local testing",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if err := validateProductionSigningKey(); err != nil {
				return err
			}
			authServer := NewAuthServer(serverName, telemetry.NewLogger())
			scopes := []string{"tools:read", "tools:execute"}
			scopes = append(scopes, extraScopes...)
			token, err := authServer.GenerateAccessToken(args[0], scopes, 24*time.Hour)
			if err != nil {
				return fmt.Errorf("generating token: %w", err)
			}
			fmt.Printf("Generated 24-hour Bearer Token for %q (scopes: %s):\n\n%s\n",
				args[0], strings.Join(scopes, " "), token)
			return nil
		},
	}
	tokenCmd.Flags().StringSliceVar(&extraScopes, "scope", nil, "Additional OAuth scopes to grant (e.g. admin:access)")

	rootCmd.AddCommand(tokenCmd)
	if err := rootCmd.Execute(); err != nil {
		os.Exit(1)
	}
}
