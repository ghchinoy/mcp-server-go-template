package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	sdkauth "github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
)

const (
	defaultDevSigningKey   = "template-development-signing-key-32bytes!"
	maxCIMDResponseBytes   = 64 * 1024
	defaultTokenClockSkew  = 30 * time.Second
	defaultAuthCodeTTL     = 5 * time.Minute
	defaultAccessTokenTTL  = 1 * time.Hour
	protectedResourcePath  = "/.well-known/oauth-protected-resource"
	authServerMetadataPath = "/.well-known/oauth-authorization-server"
)

var supportedScopes = []string{"tools:read", "tools:execute", "admin:access"}

// AuthServer manages OAuth 2.1 metadata discovery (RFC 9728 / RFC 8414),
// Dynamic Client Registration (RFC 7591), Client ID Metadata Documents (CIMD),
// authorization code generation with PKCE S256, and stateless JWT token issuance.
//
// In this template, ephemeral authorization codes and registered clients live in memory.
// For production multi-instance Cloud Run deployments, swap the stores for Firestore/PostgreSQL/Redis.
type AuthServer struct {
	mu            sync.RWMutex
	signingKey    []byte
	serverName    string
	publicBaseURL string
	logger        *slog.Logger
	httpClient    *http.Client
	authCodes     map[string]AuthCode
	clients       map[string]RegisteredClient
	allowedUsers  map[string]bool
}

// AuthCode stores ephemeral OAuth 2.1 authorization code state for PKCE verification.
type AuthCode struct {
	Code                string
	ClientID            string
	RedirectURI         string
	CodeChallenge       string
	CodeChallengeMethod string
	Resource            string
	Scope               string
	UserID              string
	ExpiresAt           time.Time
}

// RegisteredClient represents an OAuth 2.1 public client registered via RFC 7591 DCR
// or resolved via a Client ID Metadata Document (CIMD).
type RegisteredClient struct {
	ClientID     string   `json:"client_id"`
	ClientName   string   `json:"client_name,omitempty"`
	RedirectURIs []string `json:"redirect_uris"`
	IssuedAt     int64    `json:"client_id_issued_at,omitempty"`
}

// AccessTokenClaims defines the JWT v5 claims carried by stateless Bearer tokens.
type AccessTokenClaims struct {
	jwt.RegisteredClaims
	Scopes    []string `json:"scopes,omitempty"`
	Scope     string   `json:"scope,omitempty"`
	TokenType string   `json:"type,omitempty"`
}

// NewAuthServer creates an AuthServer configured from environment variables.
func NewAuthServer(serverName string, logger *slog.Logger) *AuthServer {
	if logger == nil {
		logger = slog.Default()
	}

	signingKey := []byte(os.Getenv("JWT_SIGNING_KEY"))
	if len(signingKey) == 0 {
		signingKey = []byte(defaultDevSigningKey)
		logger.Warn("JWT_SIGNING_KEY is unset; using development fallback signing key (set a 32+ byte secret in production)")
	}

	publicBaseURL := strings.TrimRight(strings.TrimSpace(os.Getenv("PUBLIC_BASE_URL")), "/")

	return &AuthServer{
		signingKey:    signingKey,
		serverName:    serverName,
		publicBaseURL: publicBaseURL,
		logger:        logger,
		httpClient:    SafeHTTPClient(),
		authCodes:     make(map[string]AuthCode),
		clients:       make(map[string]RegisteredClient),
		allowedUsers:  map[string]bool{"developer@example.com": true},
	}
}

type contextKey string

const claimsContextKey contextKey = "jwt_claims"

// ContextWithClaims injects parsed JWT claims into a context.
func ContextWithClaims(ctx context.Context, claims jwt.MapClaims) context.Context {
	return context.WithValue(ctx, claimsContextKey, claims)
}

// ClaimsFromContext extracts JWT claims from context if present.
func ClaimsFromContext(ctx context.Context) (jwt.MapClaims, bool) {
	if ctx == nil {
		return nil, false
	}
	claims, ok := ctx.Value(claimsContextKey).(jwt.MapClaims)
	return claims, ok
}

// HasScope checks whether a claim map contains the required scope.
// It supports both string arrays (e.g. ["tools:read", "admin:access"]) and
// space-delimited string claims (e.g. "tools:read admin:access").
func HasScope(claims jwt.MapClaims, requiredScope string) bool {
	if claims == nil || requiredScope == "" {
		return false
	}

	scopeClaim, exists := claims["scopes"]
	if !exists {
		scopeClaim = claims["scope"]
	}
	if scopeClaim == nil {
		return false
	}

	switch v := scopeClaim.(type) {
	case []any:
		for _, item := range v {
			if s, ok := item.(string); ok && (s == requiredScope || s == "*") {
				return true
			}
		}
	case []string:
		for _, s := range v {
			if s == requiredScope || s == "*" {
				return true
			}
		}
	case string:
		for s := range strings.FieldsSeq(v) {
			if s == requiredScope || s == "*" {
				return true
			}
		}
	}
	return false
}

func tokenInfoHasScope(info *sdkauth.TokenInfo, requiredScope string) bool {
	if info == nil || requiredScope == "" {
		return false
	}
	for _, s := range info.Scopes {
		if s == requiredScope || s == "*" {
			return true
		}
	}
	return false
}

// RequireScope is a generic type-safe decorator that gates individual MCP tool handlers
// behind a specific required OAuth scope (Principle of Least Privilege).
//
// It inspects the go-sdk auth.TokenInfo populated by RequireBearerToken first and
// falls back to custom jwt.MapClaims injected via ContextWithClaims.
func RequireScope[In, Out any](
	requiredScope string,
	handler func(context.Context, *mcp.CallToolRequest, In) (*mcp.CallToolResult, Out, error),
) func(context.Context, *mcp.CallToolRequest, In) (*mcp.CallToolResult, Out, error) {
	return func(ctx context.Context, req *mcp.CallToolRequest, args In) (*mcp.CallToolResult, Out, error) {
		authorized := tokenInfoHasScope(sdkauth.TokenInfoFromContext(ctx), requiredScope)
		if !authorized {
			if claims, ok := ClaimsFromContext(ctx); ok {
				authorized = HasScope(claims, requiredScope)
			}
		}

		if !authorized {
			var zeroOut Out
			return &mcp.CallToolResult{
				Content: []mcp.Content{
					&mcp.TextContent{
						Text: fmt.Sprintf(
							"Permission Denied: Caller lacks required OAuth scope %q. "+
								"Upgrade permissions at the authorization portal or request this scope from your administrator.",
							requiredScope,
						),
					},
				},
				IsError: true,
			}, zeroOut, nil
		}
		return handler(ctx, req, args)
	}
}

// ── Ingress Middleware: Official go-sdk/auth Stateless JWT Validation ───────

// VerifyToken implements sdkauth.TokenVerifier for HMAC-SHA256 Bearer JWTs,
// enforcing signing method pinning, expiration, and RFC 8707 audience binding.
func (a *AuthServer) VerifyToken(_ context.Context, tokenStr string, req *http.Request) (*sdkauth.TokenInfo, error) {
	claims := &AccessTokenClaims{}
	token, err := jwt.ParseWithClaims(
		tokenStr,
		claims,
		func(t *jwt.Token) (any, error) {
			return a.signingKey, nil
		},
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithLeeway(defaultTokenClockSkew),
	)
	if err != nil || !token.Valid {
		requestLoggerWithBase(a.logger, req).Warn("access token rejected",
			"event", "auth_rejected",
			"reason", "invalid_or_expired",
		)
		return nil, fmt.Errorf("%w: access token is invalid or expired", sdkauth.ErrInvalidToken)
	}
	if claims.ExpiresAt == nil {
		requestLoggerWithBase(a.logger, req).Warn("access token rejected",
			"event", "auth_rejected",
			"reason", "missing_exp",
		)
		return nil, fmt.Errorf("%w: access token is missing exp claim", sdkauth.ErrInvalidToken)
	}

	// Enforce RFC 8707 Resource Indicators when an audience claim is present on the token.
	if len(claims.Audience) > 0 && req != nil {
		baseURL := a.baseURL(req)
		allowedResources := []string{
			baseURL + "/mcp",
			baseURL + "/sse",
			baseURL,
		}
		matched := false
		for _, res := range allowedResources {
			if oauthex.MatchesResource(claims.Audience, res) {
				matched = true
				break
			}
		}
		if !matched {
			requestLoggerWithBase(a.logger, req).Warn("access token audience mismatch",
				"event", "auth_rejected",
				"reason", "audience_mismatch",
			)
			return nil, fmt.Errorf("%w: token audience does not match this MCP resource", sdkauth.ErrInvalidToken)
		}
	}

	scopes := extractScopes(claims)
	return &sdkauth.TokenInfo{
		UserID:     claims.Subject,
		Scopes:     scopes,
		Expiration: claims.ExpiresAt.Time,
		Extra: map[string]any{
			"issuer":     claims.Issuer,
			"token_type": claims.TokenType,
		},
	}, nil
}

func extractScopes(claims *AccessTokenClaims) []string {
	var scopes []string
	seen := make(map[string]struct{}, len(claims.Scopes))
	for _, s := range claims.Scopes {
		if s == "" {
			continue
		}
		if _, ok := seen[s]; !ok {
			seen[s] = struct{}{}
			scopes = append(scopes, s)
		}
	}
	for s := range strings.FieldsSeq(claims.Scope) {
		if _, ok := seen[s]; !ok {
			seen[s] = struct{}{}
			scopes = append(scopes, s)
		}
	}
	return scopes
}

// RequireBearer gates downstream HTTP handlers behind official go-sdk/auth
// Bearer token verification with RFC 9728 WWW-Authenticate challenges.
//
// Per OAuth 2.1, bearer tokens are accepted exclusively in the Authorization header
// (query-string token parameters are intentionally rejected).
func (a *AuthServer) RequireBearer(next http.Handler) http.Handler {
	if a.publicBaseURL != "" {
		middleware := sdkauth.RequireBearerToken(a.VerifyToken, &sdkauth.RequireBearerTokenOptions{
			ResourceMetadataURL: a.publicBaseURL + protectedResourcePath,
			ClockSkew:           defaultTokenClockSkew,
		})
		return middleware(next)
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		middleware := sdkauth.RequireBearerToken(a.VerifyToken, &sdkauth.RequireBearerTokenOptions{
			ResourceMetadataURL: a.baseURL(r) + protectedResourcePath,
			ClockSkew:           defaultTokenClockSkew,
		})
		middleware(next).ServeHTTP(w, r)
	})
}

// ── OAuth 2.1 Discovery Endpoints ───────────────────────────────────────────

// HandleProtectedResourceMetadata serves RFC 9728 Protected Resource Metadata
// using the official go-sdk/auth ProtectedResourceMetadataHandler.
func (a *AuthServer) HandleProtectedResourceMetadata(w http.ResponseWriter, r *http.Request) {
	baseURL := a.baseURL(r)
	resource := baseURL + "/mcp"
	if strings.HasSuffix(r.URL.Path, "/sse") {
		resource = baseURL + "/sse"
	}

	handler := sdkauth.ProtectedResourceMetadataHandler(&oauthex.ProtectedResourceMetadata{
		Resource:               resource,
		AuthorizationServers:   []string{baseURL},
		ScopesSupported:        supportedScopes,
		BearerMethodsSupported: []string{"header"},
		ResourceName:           a.serverName,
	})
	handler.ServeHTTP(w, r)
}

// HandleAuthServerMetadata serves RFC 8414 OAuth 2.0 Authorization Server Metadata.
func (a *AuthServer) HandleAuthServerMetadata(w http.ResponseWriter, r *http.Request) {
	baseURL := a.baseURL(r)
	meta := map[string]any{
		"issuer":                                         baseURL,
		"authorization_endpoint":                         baseURL + "/authorize",
		"token_endpoint":                                 baseURL + "/api/oauth/token",
		"registration_endpoint":                          baseURL + "/api/oauth/register",
		"response_types_supported":                       []string{"code"},
		"grant_types_supported":                          []string{"authorization_code"},
		"code_challenge_methods_supported":               []string{"S256"},
		"token_endpoint_auth_methods_supported":          []string{"none"},
		"scopes_supported":                               supportedScopes,
		"client_id_metadata_document_supported":          true,
		"authorization_response_iss_parameter_supported": true,
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	_ = json.NewEncoder(w).Encode(meta)
}

// ── Dynamic Client Registration (RFC 7591) ──────────────────────────────────

// HandleClientRegistration processes public client auto-registration (RFC 7591).
func (a *AuthServer) HandleClientRegistration(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		RedirectURIs []string `json:"redirect_uris"`
		ClientName   string   `json:"client_name"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxCIMDResponseBytes)
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.RedirectURIs) == 0 {
		http.Error(w, "Invalid client registration payload", http.StatusBadRequest)
		return
	}

	for _, rawURI := range req.RedirectURIs {
		if !isValidRedirectURIFormat(rawURI) {
			http.Error(w, "Invalid redirect_uri in client registration", http.StatusBadRequest)
			return
		}
	}

	clientID := "mcp-client-" + uuid.New().String()
	client := RegisteredClient{
		ClientID:     clientID,
		ClientName:   req.ClientName,
		RedirectURIs: req.RedirectURIs,
		IssuedAt:     time.Now().Unix(),
	}

	a.mu.Lock()
	a.evictClientsIfFullLocked()
	a.clients[clientID] = client
	a.mu.Unlock()

	requestLoggerWithBase(a.logger, r).Info("registered public OAuth client",
		"event", "dcr_registered",
		"client_id", clientID,
		"redirect_uri_count", len(client.RedirectURIs),
	)

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(client)
}

func (a *AuthServer) evictClientsIfFullLocked() {
	if len(a.clients) < maxRegisteredClients {
		return
	}
	var oldestID string
	var oldestIssued int64
	for id, c := range a.clients {
		if oldestID == "" || c.IssuedAt < oldestIssued {
			oldestID = id
			oldestIssued = c.IssuedAt
		}
	}
	if oldestID != "" {
		delete(a.clients, oldestID)
	}
}

func (a *AuthServer) evictAuthCodesIfFullLocked(now time.Time) {
	if len(a.authCodes) < maxPendingAuthCodes {
		return
	}
	for k, c := range a.authCodes {
		if now.After(c.ExpiresAt) {
			delete(a.authCodes, k)
		}
	}
	if len(a.authCodes) < maxPendingAuthCodes {
		return
	}
	var oldestCode string
	var oldestExp time.Time
	for k, c := range a.authCodes {
		if oldestCode == "" || c.ExpiresAt.Before(oldestExp) {
			oldestCode = k
			oldestExp = c.ExpiresAt
		}
	}
	if oldestCode != "" {
		delete(a.authCodes, oldestCode)
	}
}

// ── Authorization & Consent (RFC 7636 PKCE + CIMD) ──────────────────────────

// HandleAuthorize validates the client (DCR or SSRF-safe CIMD), verifies PKCE S256
// parameters, and issues an ephemeral authorization code with RFC 9207 iss binding.
func (a *AuthServer) HandleAuthorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	clientID := q.Get("client_id")
	redirectURI := q.Get("redirect_uri")
	state := q.Get("state")
	codeChallenge := q.Get("code_challenge")
	codeChallengeMethod := q.Get("code_challenge_method")
	resource := q.Get("resource")
	scope := q.Get("scope")

	if clientID == "" || redirectURI == "" || codeChallenge == "" {
		http.Error(w, "Missing required OAuth parameters (client_id, redirect_uri, code_challenge)", http.StatusBadRequest)
		return
	}
	if codeChallengeMethod != "S256" {
		http.Error(w, "OAuth 2.1 requires code_challenge_method=S256", http.StatusBadRequest)
		return
	}

	client, err := a.resolveClient(r.Context(), clientID)
	if err != nil {
		a.logger.Warn("rejected OAuth client", "client_id", clientID, "error", err)
		http.Error(w, "Unknown or invalid OAuth client", http.StatusBadRequest)
		return
	}
	if !clientAllowsRedirectURI(client, redirectURI) {
		http.Error(w, "redirect_uri is not registered for this client", http.StatusBadRequest)
		return
	}

	code := "code-" + uuid.New().String()
	authCode := AuthCode{
		Code:                code,
		ClientID:            clientID,
		RedirectURI:         redirectURI,
		CodeChallenge:       codeChallenge,
		CodeChallengeMethod: codeChallengeMethod,
		Resource:            resource,
		Scope:               scope,
		UserID:              "developer@example.com",
		ExpiresAt:           time.Now().Add(defaultAuthCodeTTL),
	}

	a.mu.Lock()
	a.evictAuthCodesIfFullLocked(time.Now())
	a.authCodes[code] = authCode
	a.mu.Unlock()

	parsedRedirect, err := url.Parse(redirectURI)
	if err != nil {
		http.Error(w, "Invalid redirect_uri", http.StatusBadRequest)
		return
	}
	params := parsedRedirect.Query()
	params.Set("code", code)
	params.Set("iss", a.baseURL(r))
	if state != "" {
		params.Set("state", state)
	}
	parsedRedirect.RawQuery = params.Encode()

	http.Redirect(w, r, parsedRedirect.String(), http.StatusFound)
}

func (a *AuthServer) resolveClient(ctx context.Context, clientID string) (RegisteredClient, error) {
	a.mu.RLock()
	client, ok := a.clients[clientID]
	a.mu.RUnlock()
	if ok {
		return client, nil
	}

	// Client ID Metadata Document (CIMD): HTTPS URL identifying the client metadata JSON.
	if strings.HasPrefix(clientID, "https://") {
		return a.fetchClientIDMetadataDocument(ctx, clientID)
	}

	return RegisteredClient{}, fmt.Errorf("client %q is not registered", clientID)
}

func (a *AuthServer) fetchClientIDMetadataDocument(ctx context.Context, metadataURL string) (RegisteredClient, error) {
	parsed, err := url.Parse(metadataURL)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.Path == "" || parsed.Path == "/" {
		return RegisteredClient{}, fmt.Errorf("invalid CIMD client_id URL %q", metadataURL)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, metadataURL, nil)
	if err != nil {
		return RegisteredClient{}, fmt.Errorf("creating CIMD request: %w", err)
	}
	req.Header.Set("Accept", "application/json")

	resp, err := a.httpClient.Do(req)
	if err != nil {
		return RegisteredClient{}, fmt.Errorf("fetching CIMD metadata: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return RegisteredClient{}, fmt.Errorf("CIMD endpoint returned status %d", resp.StatusCode)
	}

	var doc RegisteredClient
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxCIMDResponseBytes)).Decode(&doc); err != nil {
		return RegisteredClient{}, fmt.Errorf("decoding CIMD metadata: %w", err)
	}
	if doc.ClientID != metadataURL {
		return RegisteredClient{}, fmt.Errorf("CIMD client_id %q does not match URL %q", doc.ClientID, metadataURL)
	}
	if len(doc.RedirectURIs) == 0 {
		return RegisteredClient{}, errors.New("CIMD metadata declares no redirect_uris")
	}
	return doc, nil
}

// HandleTokenExchange exchanges authorization code + PKCE verifier for a signed stateless JWT.
func (a *AuthServer) HandleTokenExchange(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxCIMDResponseBytes)
	if err := r.ParseForm(); err != nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "Malformed token request body")
		return
	}

	code := r.FormValue("code")
	codeVerifier := r.FormValue("code_verifier")
	redirectURI := r.FormValue("redirect_uri")
	clientID := r.FormValue("client_id")
	resource := r.FormValue("resource")

	a.mu.Lock()
	authCode, exists := a.authCodes[code]
	if exists {
		delete(a.authCodes, code) // One-time use
	}
	a.mu.Unlock()

	if !exists || time.Now().After(authCode.ExpiresAt) {
		writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "Authorization code invalid or expired")
		return
	}
	if clientID != "" && clientID != authCode.ClientID {
		writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "client_id mismatch")
		return
	}
	if redirectURI != "" && !validateRedirectURI(authCode.RedirectURI, redirectURI) {
		writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "Redirect URI mismatch")
		return
	}

	// Verify PKCE S256 verifier
	h := sha256.Sum256([]byte(codeVerifier))
	computedChallenge := base64.RawURLEncoding.EncodeToString(h[:])
	if computedChallenge != authCode.CodeChallenge {
		writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "PKCE code verification failed")
		return
	}

	// Enforce RFC 8707 resource consistency when supplied at both endpoints.
	effectiveResource := authCode.Resource
	if resource != "" {
		if effectiveResource != "" && !oauthex.MatchesResource([]string{effectiveResource}, resource) {
			writeOAuthError(w, http.StatusBadRequest, "invalid_target", "Requested resource does not match authorization grant")
			return
		}
		effectiveResource = resource
	}
	if effectiveResource == "" {
		effectiveResource = a.baseURL(r) + "/mcp"
	}

	grantedScopes := []string{"tools:read", "tools:execute"}
	token, err := a.GenerateAccessTokenForResource(authCode.UserID, grantedScopes, defaultAccessTokenTTL, a.baseURL(r), effectiveResource)
	if err != nil {
		writeOAuthError(w, http.StatusInternalServerError, "server_error", "Failed to generate token")
		return
	}

	requestLoggerWithBase(a.logger, r).Info("issued access token",
		"event", "token_issued",
		"sub", authCode.UserID,
		"client_id", authCode.ClientID,
	)

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"access_token": token,
		"token_type":   "Bearer",
		"expires_in":   int(defaultAccessTokenTTL.Seconds()),
		"scope":        strings.Join(grantedScopes, " "),
	})
}

func writeOAuthError(w http.ResponseWriter, status int, errCode, errDesc string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{
		"error":             errCode,
		"error_description": errDesc,
	})
}

// GenerateAccessToken creates a signed HS256 JWT v5 access token for a specific user ID.
func (a *AuthServer) GenerateAccessToken(userID string, scopes []string, duration time.Duration) (string, error) {
	return a.GenerateAccessTokenForResource(userID, scopes, duration, a.serverName, "")
}

// GenerateAccessTokenForResource creates a signed HS256 JWT v5 access token bound
// to an optional RFC 8707 resource audience.
func (a *AuthServer) GenerateAccessTokenForResource(userID string, scopes []string, duration time.Duration, issuer, resource string) (string, error) {
	now := time.Now()
	registered := jwt.RegisteredClaims{
		Issuer:    issuer,
		Subject:   userID,
		IssuedAt:  jwt.NewNumericDate(now),
		ExpiresAt: jwt.NewNumericDate(now.Add(duration)),
	}
	if resource != "" {
		registered.Audience = jwt.ClaimStrings{resource}
	}

	claims := AccessTokenClaims{
		RegisteredClaims: registered,
		Scopes:           scopes,
		Scope:            strings.Join(scopes, " "),
		TokenType:        "access",
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString(a.signingKey)
}

// ── SSRF-Safe Dynamic Client Validation Dialer ──────────────────────────────

// SafeHTTPClient returns an HTTP client configured with dialer checks that block
// private, loopback, link-local, multicast, and unspecified IP addresses when
// resolving remote metadata documents (CIMD).
func SafeHTTPClient() *http.Client {
	return &http.Client{
		Timeout: 5 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return errors.New("stopped after 3 redirects")
			}
			if req.URL.Scheme != "https" {
				return fmt.Errorf("redirect to non-HTTPS scheme %q blocked", req.URL.Scheme)
			}
			return nil
		},
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				host, port, err := net.SplitHostPort(addr)
				if err != nil {
					return nil, err
				}

				ips, err := net.DefaultResolver.LookupIP(ctx, "ip", host)
				if err != nil {
					return nil, err
				}
				if len(ips) == 0 {
					return nil, fmt.Errorf("no IP addresses resolved for %q", host)
				}

				for _, ip := range ips {
					if isBlockedIP(ip) {
						return nil, fmt.Errorf("connection to private/loopback IP blocked by SSRF defense: %s", ip)
					}
				}

				dialer := net.Dialer{Timeout: 3 * time.Second}
				return dialer.DialContext(ctx, network, net.JoinHostPort(ips[0].String(), port))
			},
		},
	}
}

func isBlockedIP(ip net.IP) bool {
	return ip.IsLoopback() ||
		ip.IsPrivate() ||
		ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() ||
		ip.IsMulticast() ||
		ip.IsUnspecified()
}

func (a *AuthServer) baseURL(r *http.Request) string {
	if a.publicBaseURL != "" {
		return a.publicBaseURL
	}
	scheme := "http"
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

func clientAllowsRedirectURI(client RegisteredClient, redirectURI string) bool {
	for _, registered := range client.RedirectURIs {
		if validateRedirectURI(registered, redirectURI) {
			return true
		}
	}
	return false
}

func isValidRedirectURIFormat(rawURI string) bool {
	u, err := url.Parse(rawURI)
	if err != nil || u.Scheme == "" {
		return false
	}
	if u.Scheme == "https" {
		return u.Host != ""
	}
	if u.Scheme == "http" {
		host := u.Hostname()
		return host == "localhost" || host == "127.0.0.1" || host == "::1"
	}
	// Custom native-app URI schemes (RFC 8252) are permitted if non-empty.
	return u.Scheme != "javascript" && u.Scheme != "data"
}

// validateRedirectURI verifies redirect URIs with loopback port agnosticism (RFC 8252).
func validateRedirectURI(expected, actual string) bool {
	if expected == actual {
		return true
	}
	expURL, err1 := url.Parse(expected)
	actURL, err2 := url.Parse(actual)
	if err1 != nil || err2 != nil {
		return false
	}
	if expURL.Scheme != actURL.Scheme {
		return false
	}

	isLoopback := func(host string) bool {
		return host == "localhost" || host == "127.0.0.1" || host == "::1"
	}

	if isLoopback(expURL.Hostname()) && isLoopback(actURL.Hostname()) {
		return expURL.Path == actURL.Path
	}
	return false
}
