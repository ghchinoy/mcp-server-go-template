package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/ghchinoy/mcpkit/feedback"
	"github.com/ghchinoy/mcpkit/netsec"
	"github.com/ghchinoy/mcpkit/skills"
	"github.com/ghchinoy/mcpkit/telemetry"
	"github.com/ghchinoy/mcpkit/transport"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
)

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestMCPServer_StreamableHTTP(t *testing.T) {
	logger := testLogger()
	mcpServer := NewMCPServer(logger)
	authServer := NewAuthServer("test-server", logger)
	ts := httptest.NewServer(buildHTTPMux(mcpServer, authServer, false, logger))
	defer ts.Close()

	ctx := t.Context()
	transport := &mcp.StreamableClientTransport{
		Endpoint:             ts.URL + "/mcp",
		DisableStandaloneSSE: true,
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "streamable-test-client", Version: "1.0.0"}, nil)

	cs, err := client.Connect(ctx, transport, nil)
	if err != nil {
		t.Fatalf("client.Connect(%q) failed: %v", transport.Endpoint, err)
	}
	defer cs.Close()

	// 1. Verify Tools, Annotations, and Icons
	toolsResult, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("cs.ListTools() failed: %v", err)
	}
	if len(toolsResult.Tools) != 4 {
		t.Fatalf("cs.ListTools() returned %d tools, want 4", len(toolsResult.Tools))
	}
	for _, tool := range toolsResult.Tools {
		if tool.Annotations == nil {
			t.Errorf("tool %q has nil Annotations, want populated ToolAnnotations", tool.Name)
		}
		if len(tool.Icons) == 0 {
			t.Errorf("tool %q has no Icons, want at least 1", tool.Name)
		}
	}

	// 2. Test Echo Tool
	echoRes, err := cs.CallTool(ctx, &mcp.CallToolParams{
		Name:      "echo",
		Arguments: map[string]any{"message": "Hello MCP 2026"},
	})
	if err != nil {
		t.Fatalf("cs.CallTool(%q) failed: %v", "echo", err)
	}
	echoText := echoRes.Content[0].(*mcp.TextContent).Text
	if !strings.Contains(echoText, "Hello MCP 2026") {
		t.Errorf("echo tool output = %q, want substring %q", echoText, "Hello MCP 2026")
	}

	// 3. Test Dictionary Lookup Tool
	dictRes, err := cs.CallTool(ctx, &mcp.CallToolParams{
		Name:      "dictionary_lookup",
		Arguments: map[string]any{"query": "star"},
	})
	if err != nil {
		t.Fatalf("cs.CallTool(%q) failed: %v", "dictionary_lookup", err)
	}
	dictText := dictRes.Content[0].(*mcp.TextContent).Text
	if !strings.Contains(dictText, "celestial") {
		t.Errorf("dictionary_lookup(%q) output = %q, want substring %q", "star", dictText, "celestial")
	}

	// 4. Test System Info Tool
	sysRes, err := cs.CallTool(ctx, &mcp.CallToolParams{
		Name:      "system_info",
		Arguments: map[string]any{},
	})
	if err != nil {
		t.Fatalf("cs.CallTool(%q) failed: %v", "system_info", err)
	}
	sysText := sysRes.Content[0].(*mcp.TextContent).Text
	if !strings.Contains(sysText, "Go Version") {
		t.Errorf("system_info output = %q, want substring %q", sysText, "Go Version")
	}

	// 5. Test Resource Template (lexicon://word/{word}) and Stats Resource
	templates, err := cs.ListResourceTemplates(ctx, nil)
	if err != nil {
		t.Fatalf("cs.ListResourceTemplates() failed: %v", err)
	}
	if len(templates.ResourceTemplates) != 1 || templates.ResourceTemplates[0].URITemplate != lexiconURITemplate {
		t.Fatalf("cs.ListResourceTemplates(nil) = %+v, want template %q", templates.ResourceTemplates, lexiconURITemplate)
	}

	lexRes, err := cs.ReadResource(ctx, &mcp.ReadResourceParams{URI: "lexicon://word/wisdom"})
	if err != nil {
		t.Fatalf("cs.ReadResource(%q) failed: %v", "lexicon://word/wisdom", err)
	}
	if len(lexRes.Contents) == 0 || !strings.Contains(lexRes.Contents[0].Text, "philosophy") {
		t.Errorf("ReadResource(%q) = %+v, want entry containing %q", "lexicon://word/wisdom", lexRes.Contents, "philosophy")
	}

	statsRes, err := cs.ReadResource(ctx, &mcp.ReadResourceParams{URI: statsResourceURI})
	if err != nil {
		t.Fatalf("cs.ReadResource(%q) failed: %v", statsResourceURI, err)
	}
	if len(statsRes.Contents) == 0 || !strings.Contains(statsRes.Contents[0].Text, "go_version") {
		t.Errorf("ReadResource(%q) = %+v, want JSON containing %q", statsResourceURI, statsRes.Contents, "go_version")
	}

	// 6. Test Argument Completions (Prompt + Resource Template)
	promptComp, err := cs.Complete(ctx, &mcp.CompleteParams{
		Ref:      &mcp.CompleteReference{Type: "ref/prompt", Name: "guided-lookup"},
		Argument: mcp.CompleteParamsArgument{Name: "word", Value: "st"},
	})
	if err != nil {
		t.Fatalf("cs.Complete(prompt, %q) failed: %v", "st", err)
	}
	if len(promptComp.Completion.Values) != 1 || promptComp.Completion.Values[0] != "star" {
		t.Errorf("Complete(prompt, %q) = %v, want [star]", "st", promptComp.Completion.Values)
	}

	resComp, err := cs.Complete(ctx, &mcp.CompleteParams{
		Ref:      &mcp.CompleteReference{Type: "ref/resource", URI: lexiconURITemplate},
		Argument: mcp.CompleteParamsArgument{Name: "word", Value: "ha"},
	})
	if err != nil {
		t.Fatalf("cs.Complete(resource, %q) failed: %v", "ha", err)
	}
	if len(resComp.Completion.Values) != 1 || resComp.Completion.Values[0] != "haven" {
		t.Errorf("Complete(resource, %q) = %v, want [haven]", "ha", resComp.Completion.Values)
	}
}

func TestMultiplexer_ForceSSEHeaderGETOnly(t *testing.T) {
	logger := testLogger()
	mcpServer := NewMCPServer(logger)
	mux := transport.NewMultiplexer(
		func(_ *http.Request) *mcp.Server { return mcpServer },
		&transport.MultiplexerOptions{Logger: logger},
	)

	// POST with X-Mcp-Force-Sse and no query sessionId routes to Streamable HTTP
	// (legacy SSEHandler rejects POST without ?sessionid=... with 400).
	initBody := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2026-07-28","capabilities":{},"clientInfo":{"name":"probe","version":"1.0"}}}`
	postReq := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(initBody))
	postReq.Header.Set("Content-Type", "application/json")
	postReq.Header.Set("Accept", "application/json, text/event-stream")
	postReq.Header.Set("X-Mcp-Force-Sse", "true")
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, postReq)
	if rr.Code != http.StatusOK {
		t.Errorf("ServeHTTP(POST /mcp, X-Mcp-Force-Sse=true) status = %d, want 200 (body: %s)", rr.Code, rr.Body.String())
	}
}

func TestMCPServer_LegacySSE(t *testing.T) {
	logger := testLogger()
	mcpServer := NewMCPServer(logger)
	multiplexer := transport.NewMultiplexer(
		func(_ *http.Request) *mcp.Server { return mcpServer },
		&transport.MultiplexerOptions{Logger: logger},
	)

	ts := httptest.NewServer(multiplexer)
	defer ts.Close()

	ctx := t.Context()
	transport := &mcp.SSEClientTransport{Endpoint: ts.URL + "/sse"}
	client := mcp.NewClient(&mcp.Implementation{Name: "sse-test-client", Version: "1.0.0"}, nil)

	cs, err := client.Connect(ctx, transport, nil)
	if err != nil {
		t.Fatalf("client.Connect(%q) failed: %v", transport.Endpoint, err)
	}
	defer cs.Close()

	toolsResult, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("cs.ListTools() over SSE failed: %v", err)
	}
	if len(toolsResult.Tools) != 4 {
		t.Errorf("cs.ListTools() over SSE returned %d tools, want 4", len(toolsResult.Tools))
	}
}

func TestAuth_RequireBearerAndPKCE(t *testing.T) {
	logger := testLogger()
	authServer := NewAuthServer("test-server", logger)
	mcpServer := NewMCPServer(logger)
	ts := httptest.NewServer(buildHTTPMux(mcpServer, authServer, true, logger))
	defer ts.Close()

	// 1. Request without token must return 401 with RFC 9728 protected-resource metadata URL
	resp, err := http.Post(ts.URL+"/mcp", "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatalf("POST /mcp without token failed: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("POST /mcp status = %d, want %d", resp.StatusCode, http.StatusUnauthorized)
	}
	wwwAuth := resp.Header.Get("WWW-Authenticate")
	wantMetaURL := ts.URL + protectedResourcePath
	if !strings.Contains(wwwAuth, wantMetaURL) {
		t.Errorf("WWW-Authenticate = %q, want RFC 9728 resource_metadata %q", wwwAuth, wantMetaURL)
	}

	// 2. OAuth 2.1: query-string bearer tokens must be rejected
	validToken, err := authServer.GenerateAccessTokenForResource("developer@example.com", []string{"tools:read", "tools:execute"}, time.Hour, ts.URL, ts.URL+"/mcp")
	if err != nil {
		t.Fatalf("GenerateAccessTokenForResource(%q, %q) failed: %v", "developer@example.com", ts.URL+"/mcp", err)
	}
	queryResp, err := http.Post(ts.URL+"/mcp?token="+url.QueryEscape(validToken), "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatalf("POST /mcp?token=... failed: %v", err)
	}
	queryResp.Body.Close()
	if queryResp.StatusCode != http.StatusUnauthorized {
		t.Errorf("POST /mcp?token=... status = %d, want %d (query tokens disallowed by OAuth 2.1)", queryResp.StatusCode, http.StatusUnauthorized)
	}

	// 3. RFC 7591 Dynamic Client Registration
	regPayload := `{"client_name":"test-client","redirect_uris":["http://127.0.0.1:8080/callback"]}`
	regResp, err := http.Post(ts.URL+"/api/oauth/register", "application/json", strings.NewReader(regPayload))
	if err != nil {
		t.Fatalf("POST /api/oauth/register failed: %v", err)
	}
	defer regResp.Body.Close()
	if regResp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/oauth/register status = %d, want %d", regResp.StatusCode, http.StatusCreated)
	}
	var regClient RegisteredClient
	if err := json.NewDecoder(regResp.Body).Decode(&regClient); err != nil {
		t.Fatalf("decoding registration response failed: %v", err)
	}

	// 4. Reject unregistered redirect_uri (prevents open redirect / auth code theft)
	codeVerifier := "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	h := sha256.Sum256([]byte(codeVerifier))
	codeChallenge := base64.RawURLEncoding.EncodeToString(h[:])

	badAuthReq := httptest.NewRequest(http.MethodGet,
		fmt.Sprintf("/authorize?client_id=%s&redirect_uri=%s&code_challenge=%s&code_challenge_method=S256",
			url.QueryEscape(regClient.ClientID), url.QueryEscape("https://evil.example/cb"), codeChallenge), nil)
	badAuthReq.Host = strings.TrimPrefix(ts.URL, "http://")
	badAuthReq.RemoteAddr = "127.0.0.1:12345"
	badAuthRec := httptest.NewRecorder()
	authServer.HandleAuthorize(badAuthRec, badAuthReq)
	if badAuthRec.Code != http.StatusBadRequest {
		t.Errorf("HandleAuthorize(unregistered redirect_uri) status = %d, want %d", badAuthRec.Code, http.StatusBadRequest)
	}

	// 5. Valid PKCE S256 Authorize + RFC 9207 iss + RFC 8707 resource Token Exchange
	authURL := fmt.Sprintf("/authorize?client_id=%s&redirect_uri=%s&code_challenge=%s&code_challenge_method=S256&state=xyz&resource=%s",
		url.QueryEscape(regClient.ClientID),
		url.QueryEscape("http://127.0.0.1:9999/callback"), // RFC 8252 loopback port agnosticism
		codeChallenge,
		url.QueryEscape(ts.URL+"/mcp"),
	)
	authReq := httptest.NewRequest(http.MethodGet, authURL, nil)
	authReq.Host = strings.TrimPrefix(ts.URL, "http://")
	authReq.RemoteAddr = "127.0.0.1:12345"
	authRec := httptest.NewRecorder()
	authServer.HandleAuthorize(authRec, authReq)

	if authRec.Code != http.StatusFound {
		t.Fatalf("HandleAuthorize(%q) status = %d, want %d: %s", authURL, authRec.Code, http.StatusFound, authRec.Body.String())
	}
	locURL, err := url.Parse(authRec.Header().Get("Location"))
	if err != nil {
		t.Fatalf("url.Parse(%q) failed: %v", authRec.Header().Get("Location"), err)
	}
	code := locURL.Query().Get("code")
	if code == "" {
		t.Fatalf("HandleAuthorize(%q) redirect %q missing code query parameter", authURL, locURL.String())
	}
	if gotIss := locURL.Query().Get("iss"); gotIss != ts.URL {
		t.Errorf("HandleAuthorize(%q) redirect iss = %q, want %q (RFC 9207)", authURL, gotIss, ts.URL)
	}

	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("code_verifier", codeVerifier)
	form.Set("client_id", regClient.ClientID)
	form.Set("redirect_uri", "http://127.0.0.1:9999/callback")
	form.Set("resource", ts.URL+"/mcp")

	tokenResp, err := http.Post(ts.URL+"/api/oauth/token", "application/x-www-form-urlencoded", strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatalf("POST /api/oauth/token failed: %v", err)
	}
	defer tokenResp.Body.Close()
	if tokenResp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(tokenResp.Body)
		t.Fatalf("POST /api/oauth/token status = %d, want %d: %s", tokenResp.StatusCode, http.StatusOK, string(body))
	}
	var tokenBody struct {
		AccessToken string `json:"access_token"`
		TokenType   string `json:"token_type"`
	}
	if err := json.NewDecoder(tokenResp.Body).Decode(&tokenBody); err != nil {
		t.Fatalf("decoding token response failed: %v", err)
	}

	// 6. Connect MCP client over Streamable HTTP using exchanged Bearer token
	ctx := t.Context()
	transport := &mcp.StreamableClientTransport{
		Endpoint:             ts.URL + "/mcp",
		DisableStandaloneSSE: true,
		HTTPClient: &http.Client{
			Transport: &bearerRoundTripper{token: tokenBody.AccessToken},
		},
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "auth-streamable-client", Version: "1.0.0"}, nil)
	cs, err := client.Connect(ctx, transport, nil)
	if err != nil {
		t.Fatalf("authenticated client.Connect(%q) failed: %v", transport.Endpoint, err)
	}
	defer cs.Close()

	toolsResult, err := cs.ListTools(ctx, nil)
	if err != nil || len(toolsResult.Tools) == 0 {
		t.Fatalf("authenticated ListTools() failed: %v", err)
	}

	// 7. Token bound to a different RFC 8707 resource must be rejected
	wrongAudToken, err := authServer.GenerateAccessTokenForResource("developer@example.com", []string{"tools:read"}, time.Hour, ts.URL, "https://other-mcp.example/mcp")
	if err != nil {
		t.Fatalf("GenerateAccessTokenForResource(wrong aud) failed: %v", err)
	}
	wrongAudReq, _ := http.NewRequestWithContext(ctx, http.MethodPost, ts.URL+"/mcp", bytes.NewBufferString(`{}`))
	wrongAudReq.Header.Set("Authorization", "Bearer "+wrongAudToken)
	wrongAudReq.Header.Set("Content-Type", "application/json")
	wrongAudResp, err := http.DefaultClient.Do(wrongAudReq)
	if err != nil {
		t.Fatalf("POST /mcp with wrong audience failed: %v", err)
	}
	wrongAudResp.Body.Close()
	if wrongAudResp.StatusCode != http.StatusUnauthorized {
		t.Errorf("POST /mcp with wrong aud status = %d, want %d", wrongAudResp.StatusCode, http.StatusUnauthorized)
	}

	// 8. Token with empty audience or untrusted issuer must be rejected
	emptyAudToken, err := authServer.GenerateAccessTokenForResource("developer@example.com", []string{"tools:read"}, time.Hour, ts.URL, "")
	if err != nil {
		t.Fatalf("GenerateAccessTokenForResource(empty aud) failed: %v", err)
	}
	if _, err := authServer.VerifyToken(ctx, emptyAudToken, wrongAudReq); err == nil {
		t.Error("VerifyToken(empty aud) succeeded, want rejection")
	}

	untrustedIssToken, err := authServer.GenerateAccessTokenForResource("developer@example.com", []string{"tools:read"}, time.Hour, "https://untrusted.example", ts.URL+"/mcp")
	if err != nil {
		t.Fatalf("GenerateAccessTokenForResource(untrusted iss) failed: %v", err)
	}
	if _, err := authServer.VerifyToken(ctx, untrustedIssToken, wrongAudReq); err == nil {
		t.Error("VerifyToken(untrusted iss) succeeded, want rejection")
	}

	// 9. HandleTokenExchange rejects missing grant_type and short PKCE verifiers
	badGrantForm := url.Values{}
	badGrantForm.Set("code", "code-missing")
	badGrantForm.Set("code_verifier", codeVerifier)
	badGrantForm.Set("client_id", regClient.ClientID)
	badGrantForm.Set("redirect_uri", "http://127.0.0.1:9999/callback")
	badGrantResp, err := http.Post(ts.URL+"/api/oauth/token", "application/x-www-form-urlencoded", strings.NewReader(badGrantForm.Encode()))
	if err != nil {
		t.Fatalf("POST /api/oauth/token without grant_type failed: %v", err)
	}
	badGrantResp.Body.Close()
	if badGrantResp.StatusCode != http.StatusBadRequest {
		t.Errorf("POST /api/oauth/token without grant_type status = %d, want 400", badGrantResp.StatusCode)
	}
}

func TestAuthServer_EphemeralKeyAndProductionGuardrails(t *testing.T) {
	t.Setenv("JWT_SIGNING_KEY", "")
	t.Setenv("K_SERVICE", "")

	if err := validateProductionSigningKey(); err != nil {
		t.Errorf("validateProductionSigningKey(local unset key) = %v, want nil", err)
	}

	a1 := NewAuthServer("test-server", testLogger())
	a2 := NewAuthServer("test-server", testLogger())
	if bytes.Equal(a1.signingKey, a2.signingKey) {
		t.Error("NewAuthServer generated identical signing keys when JWT_SIGNING_KEY is unset, want ephemeral random keys")
	}

	// Explicit short signing key must be rejected even outside Cloud Run.
	t.Setenv("JWT_SIGNING_KEY", "too-short")
	if err := validateProductionSigningKey(); err == nil {
		t.Error("validateProductionSigningKey(local short key) = nil, want error")
	}

	// Non-loopback /authorize must fail closed even when K_SERVICE is unset.
	remoteReq := httptest.NewRequest(http.MethodGet, "/authorize?client_id=x&redirect_uri=http://127.0.0.1:8080/cb&code_challenge=abc&code_challenge_method=S256", nil)
	remoteReq.Host = "mcp.example.com"
	remoteReq.RemoteAddr = "203.0.113.10:443"
	remoteRec := httptest.NewRecorder()
	a1.HandleAuthorize(remoteRec, remoteReq)
	if remoteRec.Code != http.StatusNotImplemented {
		t.Errorf("HandleAuthorize(non-loopback, K_SERVICE unset) status = %d, want 501", remoteRec.Code)
	}

	t.Setenv("JWT_SIGNING_KEY", "")
	t.Setenv("K_SERVICE", "prod-mcp")
	if err := validateProductionSigningKey(); err == nil {
		t.Error("validateProductionSigningKey(K_SERVICE=prod-mcp, unset key) = nil, want error")
	}

	req := httptest.NewRequest(http.MethodGet, "/authorize?client_id=x&redirect_uri=http://127.0.0.1:8080/cb&code_challenge=abc&code_challenge_method=S256", nil)
	req.Host = "127.0.0.1:8080"
	req.RemoteAddr = "127.0.0.1:12345"
	rec := httptest.NewRecorder()
	a1.HandleAuthorize(rec, req)
	if rec.Code != http.StatusNotImplemented {
		t.Errorf("HandleAuthorize(K_SERVICE=prod-mcp, loopback) status = %d, want 501", rec.Code)
	}
}

func TestAuth_GranularScopeGating(t *testing.T) {
	logger := testLogger()
	authServer := NewAuthServer("test-server", logger)
	mcpServer := NewMCPServer(logger)
	ts := httptest.NewServer(buildHTTPMux(mcpServer, authServer, true, logger))
	defer ts.Close()

	ctx := t.Context()

	// 1. Caller with read-only scopes (missing 'admin:access')
	readOnlyToken, err := authServer.GenerateAccessToken("user@example.com", []string{"tools:read"}, time.Hour)
	if err != nil {
		t.Fatalf("GenerateAccessToken(read-only) failed: %v", err)
	}

	readTransport := &mcp.StreamableClientTransport{
		Endpoint:             ts.URL + "/mcp",
		DisableStandaloneSSE: true,
		HTTPClient: &http.Client{
			Transport: &bearerRoundTripper{token: readOnlyToken},
		},
	}
	readClient := mcp.NewClient(&mcp.Implementation{Name: "read-client", Version: "1.0.0"}, nil)
	readSession, err := readClient.Connect(ctx, readTransport, nil)
	if err != nil {
		t.Fatalf("readClient.Connect() failed: %v", err)
	}
	defer readSession.Close()

	deniedRes, err := readSession.CallTool(ctx, &mcp.CallToolParams{
		Name:      "admin_purge_cache",
		Arguments: map[string]any{"partition": "all"},
	})
	if err != nil {
		t.Fatalf("CallTool(admin_purge_cache, read-only) protocol error: %v", err)
	}
	if !deniedRes.IsError {
		t.Errorf("CallTool(admin_purge_cache, read-only).IsError = false, want true")
	}
	errText := deniedRes.Content[0].(*mcp.TextContent).Text
	if !strings.Contains(errText, "Permission Denied") {
		t.Errorf("CallTool(admin_purge_cache, read-only) text = %q, want substring %q", errText, "Permission Denied")
	}

	// 2. Caller with 'admin:access' scope
	adminToken, err := authServer.GenerateAccessToken("admin@example.com", []string{"tools:read", "admin:access"}, time.Hour)
	if err != nil {
		t.Fatalf("GenerateAccessToken(admin) failed: %v", err)
	}

	adminTransport := &mcp.StreamableClientTransport{
		Endpoint:             ts.URL + "/mcp",
		DisableStandaloneSSE: true,
		HTTPClient: &http.Client{
			Transport: &bearerRoundTripper{token: adminToken},
		},
	}
	adminClient := mcp.NewClient(&mcp.Implementation{Name: "admin-client", Version: "1.0.0"}, nil)
	adminSession, err := adminClient.Connect(ctx, adminTransport, nil)
	if err != nil {
		t.Fatalf("adminClient.Connect() failed: %v", err)
	}
	defer adminSession.Close()

	adminRes, err := adminSession.CallTool(ctx, &mcp.CallToolParams{
		Name:      "admin_purge_cache",
		Arguments: map[string]any{"partition": "sessions"},
	})
	if err != nil {
		t.Fatalf("CallTool(admin_purge_cache, admin) failed: %v", err)
	}
	if adminRes.IsError {
		t.Errorf("CallTool(admin_purge_cache, admin).IsError = true, want false")
	}
	adminText := adminRes.Content[0].(*mcp.TextContent).Text
	if !strings.Contains(adminText, "successfully flushed partition") {
		t.Errorf("CallTool(admin_purge_cache, admin) text = %q, want substring %q", adminText, "successfully flushed partition")
	}
}

func TestProtectedResourceMetadata_Endpoints(t *testing.T) {
	logger := testLogger()
	authServer := NewAuthServer("test-server", logger)
	mcpServer := NewMCPServer(logger)
	ts := httptest.NewServer(buildHTTPMux(mcpServer, authServer, true, logger))
	defer ts.Close()

	cases := []struct {
		path         string
		wantResource string
	}{
		{path: protectedResourcePath, wantResource: ts.URL + "/mcp"},
		{path: protectedResourcePath + "/mcp", wantResource: ts.URL + "/mcp"},
		{path: protectedResourcePath + "/sse", wantResource: ts.URL + "/sse"},
	}

	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			resp, err := http.Get(ts.URL + tc.path)
			if err != nil {
				t.Fatalf("GET %q failed: %v", tc.path, err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("GET %q status = %d, want %d", tc.path, resp.StatusCode, http.StatusOK)
			}
			var meta oauthex.ProtectedResourceMetadata
			if err := json.NewDecoder(resp.Body).Decode(&meta); err != nil {
				t.Fatalf("decoding metadata from %q failed: %v", tc.path, err)
			}
			if meta.Resource != tc.wantResource {
				t.Errorf("GET %q resource = %q, want %q", tc.path, meta.Resource, tc.wantResource)
			}
			if len(meta.BearerMethodsSupported) != 1 || meta.BearerMethodsSupported[0] != "header" {
				t.Errorf("GET %q bearer_methods_supported = %v, want [header]", tc.path, meta.BearerMethodsSupported)
			}
		})
	}
}

func TestSafeHTTPClient_BlocksLoopback(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()

	client := netsec.SafeHTTPClient()
	_, err := client.Get(target.URL)
	if err == nil {
		t.Fatalf("SafeHTTPClient.Get(%q) succeeded, want SSRF loopback block error", target.URL)
	}
	if !strings.Contains(err.Error(), "SSRF defense") {
		t.Errorf("SafeHTTPClient.Get(%q) error = %v, want substring %q", target.URL, err, "SSRF defense")
	}
}

func TestSetCacheablePolicy(t *testing.T) {
	cases := []struct {
		name      string
		req       mcp.Request
		wantTTL   int
		wantScope string
	}{
		{
			name:      "stats resource is live and private",
			req:       &mcp.ReadResourceRequest{Params: &mcp.ReadResourceParams{URI: statsResourceURI}},
			wantTTL:   0,
			wantScope: "private",
		},
		{
			name:      "lexicon resource is public and cached",
			req:       &mcp.ReadResourceRequest{Params: &mcp.ReadResourceParams{URI: "lexicon://word/star"}},
			wantTTL:   lexiconEntryCacheTTLMs,
			wantScope: "public",
		},
		{
			name:      "skill resource is public and cached",
			req:       &mcp.ReadResourceRequest{Params: &mcp.ReadResourceParams{URI: "skill://dictionary-analyst/SKILL.md"}},
			wantTTL:   lexiconEntryCacheTTLMs,
			wantScope: "public",
		},
		{
			name:      "list requests are public and cached",
			req:       &mcp.ListToolsRequest{Params: &mcp.ListToolsParams{}},
			wantTTL:   listCacheTTLMs,
			wantScope: "public",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var c mcp.Cacheable
			setCacheablePolicy(t.Context(), tc.req, &c)
			if c.TTLMs != tc.wantTTL || c.CacheScope != tc.wantScope {
				t.Errorf("setCacheablePolicy(%T) = (ttlMs=%d, scope=%q), want (ttlMs=%d, scope=%q)",
					tc.req, c.TTLMs, c.CacheScope, tc.wantTTL, tc.wantScope)
			}
		})
	}
}

func TestMCPServer_SEP2640SkillsExtension(t *testing.T) {
	logger := testLogger()
	mcpServer := NewMCPServer(logger)
	authServer := NewAuthServer("test-server", logger)
	ts := httptest.NewServer(buildHTTPMux(mcpServer, authServer, false, logger))
	defer ts.Close()

	v26Meta := map[string]any{
		"io.modelcontextprotocol/protocolVersion":    "2026-07-28",
		"io.modelcontextprotocol/clientInfo":         map[string]any{"name": "skills-probe", "version": "1.0.0"},
		"io.modelcontextprotocol/clientCapabilities": map[string]any{},
	}

	callRPC := func(id int, method string, params map[string]any) map[string]any {
		t.Helper()
		params["_meta"] = v26Meta
		raw, err := json.Marshal(map[string]any{
			"jsonrpc": "2.0",
			"id":      id,
			"method":  method,
			"params":  params,
		})
		if err != nil {
			t.Fatalf("json.Marshal(%s) failed: %v", method, err)
		}
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, ts.URL+"/mcp", bytes.NewReader(raw))
		if err != nil {
			t.Fatalf("http.NewRequestWithContext(%s) failed: %v", method, err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("MCP-Protocol-Version", "2026-07-28")
		req.Header.Set("Mcp-Method", method)

		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("POST /mcp (%s) failed: %v", method, err)
		}
		defer resp.Body.Close()

		bodyBytes, _ := io.ReadAll(resp.Body)
		jsonLine := string(bodyBytes)
		for line := range strings.SplitSeq(jsonLine, "\n") {
			if after, ok := strings.CutPrefix(line, "data: "); ok {
				jsonLine = after
				break
			}
		}
		var out map[string]any
		if err := json.Unmarshal([]byte(jsonLine), &out); err != nil {
			t.Fatalf("unmarshal %s response (%q) failed: %v", method, string(bodyBytes), err)
		}
		res, ok := out["result"].(map[string]any)
		if !ok {
			t.Fatalf("RPC %s returned non-result payload: %v", method, out)
		}
		return res
	}

	disc := callRPC(1, "server/discover", map[string]any{})
	exts := disc["capabilities"].(map[string]any)["extensions"].(map[string]any)
	if _, ok := exts[skills.ExtensionID]; !ok {
		t.Fatalf("server/discover missing extension %q: %v", skills.ExtensionID, exts)
	}

	listed := callRPC(2, "skills/list", map[string]any{})
	if listed["ttlMs"] != float64(lexiconEntryCacheTTLMs) {
		t.Errorf("skills/list ttlMs = %v, want %d (SetCacheable must preserve skills.Options.CacheTTLMs)", listed["ttlMs"], lexiconEntryCacheTTLMs)
	}
	skillList := listed["skills"].([]any)
	if len(skillList) != 1 {
		t.Fatalf("skills/list len = %d, want 1", len(skillList))
	}
	entry := skillList[0].(map[string]any)
	if entry["uri"] != "skill://dictionary-analyst/SKILL.md" {
		t.Errorf("skills/list[0].uri = %v, want %q", entry["uri"], "skill://dictionary-analyst/SKILL.md")
	}

	dirRes := callRPC(3, "resources/directory/read", map[string]any{"uri": "skill://dictionary-analyst/references"})
	if len(dirRes["resources"].([]any)) != 1 {
		t.Errorf("resources/directory/read(references) len = %d, want 1", len(dirRes["resources"].([]any)))
	}

	// Regression: valid JSON-RPC 2.0 request omitting "params" must not panic
	// in MCPTelemetryMiddleware or setCacheablePolicy.
	omitReq, err := http.NewRequestWithContext(t.Context(), http.MethodPost, ts.URL+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":4,"method":"skills/list"}`))
	if err != nil {
		t.Fatalf("http.NewRequestWithContext(skills/list omit params) failed: %v", err)
	}
	omitReq.Header.Set("Content-Type", "application/json")
	omitReq.Header.Set("Accept", "application/json, text/event-stream")
	omitResp, err := http.DefaultClient.Do(omitReq)
	if err != nil {
		t.Fatalf("POST /mcp (skills/list without params) failed: %v", err)
	}
	omitBody, _ := io.ReadAll(omitResp.Body)
	omitResp.Body.Close()
	if omitResp.StatusCode != http.StatusOK || !strings.Contains(string(omitBody), `"skill://dictionary-analyst/SKILL.md"`) {
		t.Errorf("POST /mcp (skills/list without params) status=%d body=%s, want 200 with dictionary-analyst skill", omitResp.StatusCode, string(omitBody))
	}
}

func TestMCPServer_OptInFeedback(t *testing.T) {
	var logBuf bytes.Buffer
	logger := telemetry.NewCloudLoggingLogger(&logBuf, slog.LevelInfo)
	mcpServer := NewMCPServer(logger)
	authServer := NewAuthServer(serverName, logger)

	ts := httptest.NewServer(buildHTTPMux(mcpServer, authServer, true, logger))
	defer ts.Close()

	token, err := authServer.GenerateAccessTokenForResource(
		"feedback-user@example.com",
		[]string{"tools:read", "tools:execute"},
		time.Hour,
		ts.URL,
		ts.URL+"/mcp",
	)
	if err != nil {
		t.Fatalf("GenerateAccessTokenForResource(feedback-user) err = %v, want nil", err)
	}

	httpClient := &http.Client{
		Transport: &bearerRoundTripper{token: token},
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "feedback-test-client", Version: "1.0.0"}, nil)
	cs, err := client.Connect(t.Context(), &mcp.StreamableClientTransport{
		Endpoint:             ts.URL + "/mcp",
		HTTPClient:           httpClient,
		DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		t.Fatalf("client.Connect(%q) err = %v, want nil", ts.URL+"/mcp", err)
	}
	defer cs.Close()

	// By default, send_feedback must NOT be registered.
	defaultTools, err := cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatalf("cs.ListTools(default) err = %v, want nil", err)
	}
	for _, tool := range defaultTools.Tools {
		if tool.Name == feedback.DefaultToolName {
			t.Fatalf("default NewMCPServer registered %q; want strictly opt-in", feedback.DefaultToolName)
		}
	}

	// Explicitly opt in via feedback.Attach with SlogSink.
	if err := feedback.Attach(mcpServer, &feedback.Options{
		Sink:          feedback.NewSlogSink(logger),
		ServerName:    serverName,
		ServerVersion: serverVersion,
		RequiredScope: "tools:read",
		Logger:        logger,
	}); err != nil {
		t.Fatalf("feedback.Attach(mcpServer, SlogSink) err = %v, want nil", err)
	}

	callRes, err := cs.CallTool(t.Context(), &mcp.CallToolParams{
		Name: feedback.DefaultToolName,
		Arguments: map[string]any{
			"message":  "Template feedback round-trip verified (Namárië).",
			"category": "ux",
			"rating":   5,
			"context":  map[string]string{"lemma": "Dúnadan"},
		},
	})
	if err != nil {
		t.Fatalf("cs.CallTool(%q) err = %v, want nil", feedback.DefaultToolName, err)
	}
	if callRes.IsError {
		t.Fatalf("cs.CallTool(%q).IsError = true, want false; content=%+v", feedback.DefaultToolName, callRes.Content)
	}
	if !strings.Contains(logBuf.String(), `"event":"mcp_feedback_received"`) {
		t.Errorf("feedback log output = %q, want event mcp_feedback_received", logBuf.String())
	}
	if !strings.Contains(logBuf.String(), `"sub":"feedback-user@example.com"`) {
		t.Errorf("feedback log output = %q, want caller sub feedback-user@example.com", logBuf.String())
	}
	if !strings.Contains(logBuf.String(), `"lemma":"Dúnadan"`) {
		t.Errorf("feedback log output = %q, want UTF-8 context lemma Dúnadan preserved", logBuf.String())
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
