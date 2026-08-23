package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/spf13/cobra"
)

var (
	port        = "8080"
	serverName  = "mcp-server-go-template"
	requireAuth = true
)

func main() {
	if len(os.Args) > 1 && (os.Args[1] == "token" || os.Args[1] == "--help" || os.Args[1] == "-h") {
		executeCLI()
		return
	}

	if envPort := os.Getenv("PORT"); envPort != "" {
		port = envPort
	}
	if os.Getenv("DISABLE_AUTH") == "true" {
		requireAuth = false
	}

	// 1. Initialize MCP Server instance
	mcpServer := NewMCPServer()

	// 2. Initialize Ingress Multiplexer (Streamable HTTP + SSE)
	mcpMultiplexer := NewMcpMultiplexerHandler(func(r *http.Request) *mcp.Server {
		return mcpServer
	})

	// 3. Initialize OAuth 2.1 Authorization & Token Server
	authServer := NewAuthServer(serverName)

	// 4. Configure HTTP Router
	mux := http.NewServeMux()

	// Liveness & health check
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprintln(w, "ok")
	})

	// OAuth 2.1 Metadata & Registration
	mux.HandleFunc("/.well-known/oauth-protected-resource", authServer.HandleProtectedResourceMetadata)
	mux.HandleFunc("/.well-known/oauth-authorization-server", authServer.HandleAuthServerMetadata)
	mux.HandleFunc("/api/oauth/register", authServer.HandleClientRegistration)
	mux.HandleFunc("/authorize", authServer.HandleAuthorize)
	mux.HandleFunc("/api/oauth/token", authServer.HandleTokenExchange)

	// MCP Ingress endpoint (/sse and exact root /)
	var securedMCPHandler http.Handler = mcpMultiplexer
	if requireAuth {
		securedMCPHandler = authServer.RequireBearer(logMCPMethod(mcpMultiplexer))
	} else {
		securedMCPHandler = logMCPMethod(mcpMultiplexer)
		log.Println("⚠️  WARNING: Running with authentication DISABLED (DISABLE_AUTH=true). Do not expose to public ingress!")
	}

	mux.Handle("/sse", securedMCPHandler)
	mux.Handle("/{$}", securedMCPHandler) // Exact root alias for base-URL probes

	server := &http.Server{
		Addr:         ":" + port,
		Handler:      mux,
		ReadTimeout:  30 * time.Second,
		WriteTimeout: 60 * time.Second,
	}

	// Graceful shutdown handling
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)

	go func() {
		log.Printf("🚀 %s listening on http://localhost:%s", serverName, port)
		log.Printf("   ├─ MCP Endpoint: http://localhost:%s/sse", port)
		log.Printf("   ├─ OAuth Server: http://localhost:%s/.well-known/oauth-authorization-server", port)
		log.Printf("   └─ Health Check: http://localhost:%s/healthz", port)

		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("Server failed to start: %v", err)
		}
	}()

	<-stop
	log.Println("Shutting down server gracefully...")

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := server.Shutdown(ctx); err != nil {
		log.Fatalf("Server forced to shutdown: %v", err)
	}

	log.Println("Server exited cleanly.")
}

func executeCLI() {
	var rootCmd = &cobra.Command{
		Use:   "mcp-server",
		Short: "CLI helper for mcp-server-go-template",
	}

	var tokenCmd = &cobra.Command{
		Use:   "token <user-id>",
		Short: "Generate a stateless Bearer JWT for local testing",
		Args:  cobra.ExactArgs(1),
		Run: func(cmd *cobra.Command, args []string) {
			authServer := NewAuthServer(serverName)
			token, err := authServer.GenerateAccessToken(args[0], []string{"tools:read", "tools:execute"}, 24*time.Hour)
			if err != nil {
				log.Fatalf("Failed to generate token: %v", err)
			}
			fmt.Printf("Generated 24-hour Bearer Token for '%s':\n\n%s\n", args[0], token)
		},
	}

	rootCmd.AddCommand(tokenCmd)
	if err := rootCmd.Execute(); err != nil {
		os.Exit(1)
	}
}
