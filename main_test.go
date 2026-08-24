package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestMCPServer_ToolExecution(t *testing.T) {
	mcpServer := NewMCPServer()
	multiplexer := NewMcpMultiplexerHandler(func(r *http.Request) *mcp.Server {
		return mcpServer
	})

	ts := httptest.NewServer(multiplexer)
	defer ts.Close()

	ctx := context.Background()
	transport := &mcp.SSEClientTransport{Endpoint: ts.URL + "/sse"}
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1.0.0"}, nil)

	cs, err := client.Connect(ctx, transport, nil)
	if err != nil {
		t.Fatalf("Failed to connect to MCP server: %v", err)
	}
	defer cs.Close()

	// 1. Test List Tools
	toolsResult, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools failed: %v", err)
	}
	if len(toolsResult.Tools) < 3 {
		t.Errorf("Expected at least 3 tools, got %d", len(toolsResult.Tools))
	}

	// 2. Test Echo Tool
	echoRes, err := cs.CallTool(ctx, &mcp.CallToolParams{
		Name:      "echo",
		Arguments: map[string]any{"message": "Hello MCP"},
	})
	if err != nil {
		t.Fatalf("echo tool call failed: %v", err)
	}
	echoText := echoRes.Content[0].(*mcp.TextContent).Text
	if !strings.Contains(echoText, "Hello MCP") {
		t.Errorf("echo tool unexpected output: %s", echoText)
	}

	// 3. Test Dictionary Lookup Tool
	dictRes, err := cs.CallTool(ctx, &mcp.CallToolParams{
		Name:      "dictionary_lookup",
		Arguments: map[string]any{"query": "star"},
	})
	if err != nil {
		t.Fatalf("dictionary_lookup failed: %v", err)
	}
	dictText := dictRes.Content[0].(*mcp.TextContent).Text
	if !strings.Contains(dictText, "celestial") {
		t.Errorf("dictionary_lookup expected 'celestial', got: %s", dictText)
	}

	// 4. Test System Info Tool
	sysRes, err := cs.CallTool(ctx, &mcp.CallToolParams{
		Name:      "system_info",
		Arguments: map[string]any{},
	})
	if err != nil {
		t.Fatalf("system_info failed: %v", err)
	}
	sysText := sysRes.Content[0].(*mcp.TextContent).Text
	if !strings.Contains(sysText, "Go Version") {
		t.Errorf("system_info expected 'Go Version', got: %s", sysText)
	}
}

func TestAuth_RequireBearerAndPKCE(t *testing.T) {
	authServer := NewAuthServer("test-server")
	mcpServer := NewMCPServer()
	multiplexer := NewMcpMultiplexerHandler(func(r *http.Request) *mcp.Server {
		return mcpServer
	})

	securedHandler := authServer.RequireBearer(multiplexer)
	ts := httptest.NewServer(securedHandler)
	defer ts.Close()

	// 1. Request without token must return 401
	resp, err := http.Get(ts.URL + "/sse")
	if err != nil {
		t.Fatalf("GET /sse failed: %v", err)
	}
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("Expected status 401 for missing token, got %d", resp.StatusCode)
	}
	wwwAuth := resp.Header.Get("WWW-Authenticate")
	if !strings.Contains(wwwAuth, "missing_token") {
		t.Errorf("Expected WWW-Authenticate header with missing_token, got: %s", wwwAuth)
	}

	// 2. PKCE Authorization + Exchange Flow
	codeVerifier := "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	h := sha256.Sum256([]byte(codeVerifier))
	codeChallenge := base64.RawURLEncoding.EncodeToString(h[:])

	// Create test client and authorize
	authServer.mu.Lock()
	authServer.clients["client-123"] = RegisteredClient{
		ClientID:     "client-123",
		RedirectURIs: []string{"http://127.0.0.1:8080/callback"},
	}
	authServer.mu.Unlock()

	reqURL := fmt.Sprintf("/authorize?client_id=client-123&redirect_uri=%s&code_challenge=%s&code_challenge_method=S256&state=xyz",
		url.QueryEscape("http://127.0.0.1:8080/callback"), codeChallenge)

	authReq := httptest.NewRequest("GET", reqURL, nil)
	authRec := httptest.NewRecorder()
	authServer.HandleAuthorize(authRec, authReq)

	if authRec.Code != http.StatusFound {
		t.Fatalf("Authorize expected 302 redirect, got %d", authRec.Code)
	}

	loc := authRec.Header().Get("Location")
	locURL, err := url.Parse(loc)
	if err != nil {
		t.Fatalf("Failed to parse redirect location: %v", err)
	}
	code := locURL.Query().Get("code")
	if code == "" {
		t.Fatal("Expected authorization code in redirect location")
	}

	// Exchange Code for Access Token
	form := url.Values{}
	form.Set("code", code)
	form.Set("code_verifier", codeVerifier)
	form.Set("redirect_uri", "http://127.0.0.1:8080/callback")

	tokenReq := httptest.NewRequest("POST", "/api/oauth/token", strings.NewReader(form.Encode()))
	tokenReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	tokenRec := httptest.NewRecorder()
	authServer.HandleTokenExchange(tokenRec, tokenReq)

	if tokenRec.Code != http.StatusOK {
		t.Fatalf("Token exchange failed with code %d: %s", tokenRec.Code, tokenRec.Body.String())
	}

	// 3. Connect MCP client using generated valid token
	token, err := authServer.GenerateAccessToken("developer@example.com", []string{"tools:read", "tools:execute"}, time.Hour)
	if err != nil {
		t.Fatalf("Failed to generate token: %v", err)
	}

	ctx := context.Background()
	transport := &mcp.SSEClientTransport{
		Endpoint: ts.URL + "/sse",
		HTTPClient: &http.Client{
			Transport: &bearerRoundTripper{token: token},
		},
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1.0.0"}, nil)

	cs, err := client.Connect(ctx, transport, nil)
	if err != nil {
		t.Fatalf("Failed to connect with valid token: %v", err)
	}
	defer cs.Close()

	toolsResult, err := cs.ListTools(ctx, nil)
	if err != nil || len(toolsResult.Tools) == 0 {
		t.Fatalf("Authenticated ListTools failed: %v", err)
	}
}

func TestAuth_GranularScopeGating(t *testing.T) {
	authServer := NewAuthServer("test-server")
	mcpServer := NewMCPServer()
	multiplexer := NewMcpMultiplexerHandler(func(r *http.Request) *mcp.Server {
		return mcpServer
	})

	securedHandler := authServer.RequireBearer(multiplexer)
	ts := httptest.NewServer(securedHandler)
	defer ts.Close()

	ctx := context.Background()

	// 1. Caller with read-only scopes (missing 'admin:access')
	readOnlyToken, err := authServer.GenerateAccessToken("user@example.com", []string{"tools:read"}, time.Hour)
	if err != nil {
		t.Fatalf("Failed to generate read-only token: %v", err)
	}

	readTransport := &mcp.SSEClientTransport{
		Endpoint: ts.URL + "/sse",
		HTTPClient: &http.Client{
			Transport: &bearerRoundTripper{token: readOnlyToken},
		},
	}
	readClient := mcp.NewClient(&mcp.Implementation{Name: "read-client", Version: "1.0.0"}, nil)
	readSession, err := readClient.Connect(ctx, readTransport, nil)
	if err != nil {
		t.Fatalf("Failed to connect read client: %v", err)
	}
	defer readSession.Close()

	// Attempting privileged tool call must return IsError = true (Permission Denied)
	deniedRes, err := readSession.CallTool(ctx, &mcp.CallToolParams{
		Name:      "admin_purge_cache",
		Arguments: map[string]any{"partition": "all"},
	})
	if err != nil {
		t.Fatalf("Unexpected protocol error on denied tool call: %v", err)
	}
	if !deniedRes.IsError {
		t.Errorf("Expected IsError=true for unprivileged tool call, got false")
	}
	errText := deniedRes.Content[0].(*mcp.TextContent).Text
	if !strings.Contains(errText, "Permission Denied") {
		t.Errorf("Expected 'Permission Denied' in error text, got: %s", errText)
	}

	// 2. Caller with 'admin:access' scope
	adminToken, err := authServer.GenerateAccessToken("admin@example.com", []string{"tools:read", "admin:access"}, time.Hour)
	if err != nil {
		t.Fatalf("Failed to generate admin token: %v", err)
	}

	adminTransport := &mcp.SSEClientTransport{
		Endpoint: ts.URL + "/sse",
		HTTPClient: &http.Client{
			Transport: &bearerRoundTripper{token: adminToken},
		},
	}
	adminClient := mcp.NewClient(&mcp.Implementation{Name: "admin-client", Version: "1.0.0"}, nil)
	adminSession, err := adminClient.Connect(ctx, adminTransport, nil)
	if err != nil {
		t.Fatalf("Failed to connect admin client: %v", err)
	}
	defer adminSession.Close()

	adminRes, err := adminSession.CallTool(ctx, &mcp.CallToolParams{
		Name:      "admin_purge_cache",
		Arguments: map[string]any{"partition": "sessions"},
	})
	if err != nil {
		t.Fatalf("Privileged tool call failed: %v", err)
	}
	if adminRes.IsError {
		t.Errorf("Expected IsError=false for authorized admin call, got true")
	}
	adminText := adminRes.Content[0].(*mcp.TextContent).Text
	if !strings.Contains(adminText, "successfully flushed partition") {
		t.Errorf("Expected success message, got: %s", adminText)
	}
}

type bearerRoundTripper struct {
	token string
	base  http.RoundTripper
}

func (b *bearerRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	req.Header.Set("Authorization", "Bearer "+b.token)
	base := b.base
	if base == nil {
		base = http.DefaultTransport
	}
	return base.RoundTrip(req)
}
