package main

import (
	"container/list"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ghchinoy/mcpkit/authutil"
	"github.com/ghchinoy/mcpkit/netsec"
	"github.com/ghchinoy/mcpkit/telemetry"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	sdkauth "github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
)

const (
	minSigningKeyBytes     = 32
	defaultTokenClockSkew  = 30 * time.Second
	defaultAuthCodeTTL     = 5 * time.Minute
	defaultAccessTokenTTL  = 1 * time.Hour
	maxRegisteredClients   = 4096
	maxPendingAuthCodes    = 4096
	protectedResourcePath  = "/.well-known/oauth-protected-resource"
	authServerMetadataPath = "/.well-known/oauth-authorization-server"
)

var supportedScopes = []string{"tools:read", "tools:execute", "admin:access"}

// RegisteredClient represents an OAuth 2.1 public client registered via RFC 7591 DCR
// or resolved via a Client ID Metadata Document (CIMD).
type RegisteredClient = authutil.ClientMetadata

// AuthServer manages OAuth 2.1 metadata discovery (RFC 9728 / RFC 8414),
// Dynamic Client Registration (RFC 7591), Client ID Metadata Documents (CIMD),
// authorization code generation with PKCE S256, and stateless JWT token issuance.
//
// In this template, ephemeral authorization codes and registered clients live in memory.
// For production multi-instance Cloud Run deployments, swap the stores for Firestore/PostgreSQL/Redis.
type AuthServer struct {
	signingKey       []byte
	serverName       string
	publicBaseURL    string
	trustedProxyHops atomic.Int64
	logger           *slog.Logger
	cimdCache        *authutil.CIMDCache

	clientsMu   sync.RWMutex
	clients     map[string]*list.Element // value: RegisteredClient
	clientOrder *list.List               // oldest at Front(), newest at Back()

	authCodesMu   sync.Mutex
	authCodes     map[string]*list.Element // value: AuthCode
	authCodeOrder *list.List               // earliest ExpiresAt at Front(), latest at Back()

	allowedUsers map[string]bool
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

// AccessTokenClaims defines the JWT v5 claims carried by stateless Bearer tokens.
type AccessTokenClaims struct {
	jwt.RegisteredClaims
	Scopes    []string `json:"scopes,omitempty"`
	Scope     string   `json:"scope,omitempty"`
	TokenType string   `json:"type,omitempty"`
}

// validateProductionSigningKey enforces that any explicitly configured
// JWT_SIGNING_KEY is at least 32 bytes in all environments, and that managed
// Cloud Run deployments (K_SERVICE != "") do not fall back to an ephemeral key.
func validateProductionSigningKey() error {
	raw := os.Getenv("JWT_SIGNING_KEY")
	if raw != "" && len(raw) < minSigningKeyBytes {
		return fmt.Errorf("JWT_SIGNING_KEY must be at least %d bytes when set", minSigningKeyBytes)
	}
	if strings.TrimSpace(os.Getenv("K_SERVICE")) != "" && len(raw) < minSigningKeyBytes {
		return fmt.Errorf("JWT_SIGNING_KEY must be set to at least %d bytes when running in production (K_SERVICE is set)", minSigningKeyBytes)
	}
	return nil
}

// NewAuthServer creates an AuthServer configured from environment variables.
// When JWT_SIGNING_KEY is unset during local development, a process-ephemeral
// 32-byte cryptographically random key is generated (never a hardcoded secret).
func NewAuthServer(serverName string, logger *slog.Logger) *AuthServer {
	if logger == nil {
		logger = slog.Default()
	}

	signingKey := []byte(os.Getenv("JWT_SIGNING_KEY"))
	if len(signingKey) == 0 {
		signingKey = make([]byte, minSigningKeyBytes)
		if _, err := rand.Read(signingKey); err != nil {
			panic(fmt.Errorf("generating ephemeral JWT signing key: %w", err))
		}
		logger.Warn("JWT_SIGNING_KEY is unset; generated ephemeral per-process signing key (set a 32+ byte secret so CLI tokens match the server)")
	}

	publicBaseURL := strings.TrimRight(strings.TrimSpace(os.Getenv("PUBLIC_BASE_URL")), "/")

	return &AuthServer{
		signingKey:    signingKey,
		serverName:    serverName,
		publicBaseURL: publicBaseURL,
		logger:        logger,
		cimdCache:     authutil.NewCIMDCache(&authutil.CIMDCacheOptions{Client: netsec.SafeHTTPClient()}),
		clients:       make(map[string]*list.Element),
		clientOrder:   list.New(),
		authCodes:     make(map[string]*list.Element),
		authCodeOrder: list.New(),
		allowedUsers:  map[string]bool{"developer@example.com": true},
	}
}

// SetTrustedProxyHops configures the right-to-left X-Forwarded-For and
// X-Forwarded-Host hop count used for security logs and base URL derivation.
func (a *AuthServer) SetTrustedProxyHops(hops int) {
	if hops < 0 {
		hops = 0
	}
	a.trustedProxyHops.Store(int64(hops))
}

func (a *AuthServer) proxyHops() int {
	return int(a.trustedProxyHops.Load())
}

func (a *AuthServer) reqLogger(r *http.Request) *slog.Logger {
	return telemetry.RequestLogger(r,
		telemetry.WithBaseLogger(a.logger),
		telemetry.WithTrustedProxyHops(a.proxyHops()),
	)
}

func (a *AuthServer) baseURL(r *http.Request) string {
	if a.publicBaseURL != "" {
		return a.publicBaseURL
	}
	return authutil.RequestBaseURLWithProxyHops(r, a.publicBaseURL, a.proxyHops())
}

// ── Ingress Middleware: Official go-sdk/auth Stateless JWT Validation ───────

// VerifyToken implements sdkauth.TokenVerifier for HMAC-SHA256 Bearer JWTs,
// enforcing signing method pinning, expiration, token type ("access"), trusted
// issuer, and mandatory RFC 8707 audience binding.
func (a *AuthServer) VerifyToken(_ context.Context, tokenStr string, req *http.Request) (*sdkauth.TokenInfo, error) {
	claims := &AccessTokenClaims{}
	token, err := jwt.ParseWithClaims(
		tokenStr,
		claims,
		func(_ *jwt.Token) (any, error) {
			return a.signingKey, nil
		},
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithLeeway(defaultTokenClockSkew),
	)
	if err != nil || !token.Valid {
		a.reqLogger(req).Warn("access token rejected",
			"event", "auth_rejected",
			"reason", "invalid_or_expired",
		)
		return nil, fmt.Errorf("%w: access token is invalid or expired", sdkauth.ErrInvalidToken)
	}
	if claims.ExpiresAt == nil {
		a.reqLogger(req).Warn("access token rejected",
			"event", "auth_rejected",
			"reason", "missing_exp",
		)
		return nil, fmt.Errorf("%w: access token is missing exp claim", sdkauth.ErrInvalidToken)
	}
	if claims.TokenType != "access" {
		a.reqLogger(req).Warn("access token rejected",
			"event", "auth_rejected",
			"reason", "invalid_token_type",
		)
		return nil, fmt.Errorf("%w: token type must be access", sdkauth.ErrInvalidToken)
	}

	baseURL := ""
	if req != nil {
		baseURL = a.baseURL(req)
	}

	// Enforce issuer matches either this server's canonical base URL or serverName (CLI tokens).
	validIssuer := claims.Issuer != "" && (claims.Issuer == a.serverName || (baseURL != "" && claims.Issuer == baseURL))
	if !validIssuer {
		a.reqLogger(req).Warn("access token issuer mismatch",
			"event", "auth_rejected",
			"reason", "issuer_mismatch",
		)
		return nil, fmt.Errorf("%w: token issuer is not trusted", sdkauth.ErrInvalidToken)
	}

	// Enforce mandatory RFC 8707 audience binding (empty aud claims are rejected).
	if len(claims.Audience) == 0 {
		a.reqLogger(req).Warn("access token missing audience",
			"event", "auth_rejected",
			"reason", "missing_audience",
		)
		return nil, fmt.Errorf("%w: access token is missing aud claim", sdkauth.ErrInvalidToken)
	}

	allowedResources := []string{a.serverName}
	if baseURL != "" {
		allowedResources = append(allowedResources, baseURL+"/mcp", baseURL+"/sse", baseURL)
	}
	if !authutil.MatchesAnyResource(claims.Audience, allowedResources...) {
		a.reqLogger(req).Warn("access token audience mismatch",
			"event", "auth_rejected",
			"reason", "audience_mismatch",
		)
		return nil, fmt.Errorf("%w: token audience does not match this MCP resource", sdkauth.ErrInvalidToken)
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
// Bearer token verification with dynamic RFC 9728 WWW-Authenticate challenges
// and HTTP 503 Retry-After translation for transient backend outages.
//
// Per OAuth 2.1, bearer tokens are accepted exclusively in the Authorization header
// (query-string token parameters are intentionally rejected).
func (a *AuthServer) RequireBearer(next http.Handler) http.Handler {
	return authutil.RequireBearerTokenDynamic(a.VerifyToken, &authutil.DynamicBearerOptions{
		ResourceMetadataURLFunc: func(r *http.Request) string {
			return a.baseURL(r) + protectedResourcePath
		},
		ClockSkew: defaultTokenClockSkew,
	})(next)
}

// ── OAuth 2.1 Discovery Endpoints ───────────────────────────────────────────

// HandleProtectedResourceMetadata serves RFC 9728 Protected Resource Metadata
// using authutil.ProtectedResourceMetadataHandler over go-sdk/auth.
func (a *AuthServer) HandleProtectedResourceMetadata(w http.ResponseWriter, r *http.Request) {
	authutil.ProtectedResourceMetadataHandler(func(req *http.Request) *oauthex.ProtectedResourceMetadata {
		baseURL := a.baseURL(req)
		resource := baseURL + "/mcp"
		if strings.HasSuffix(req.URL.Path, "/sse") {
			resource = baseURL + "/sse"
		}
		return &oauthex.ProtectedResourceMetadata{
			Resource:               resource,
			AuthorizationServers:   []string{baseURL},
			ScopesSupported:        supportedScopes,
			BearerMethodsSupported: []string{"header"},
			ResourceName:           a.serverName,
		}
	}).ServeHTTP(w, r)
}

// HandleAuthServerMetadata serves RFC 8414 OAuth 2.0 Authorization Server Metadata
// using authutil.AuthServerMetadataHandler (omitting empty jwks_uri for HMAC servers).
func (a *AuthServer) HandleAuthServerMetadata(w http.ResponseWriter, r *http.Request) {
	authutil.AuthServerMetadataHandler(func(req *http.Request) *oauthex.AuthServerMeta {
		baseURL := a.baseURL(req)
		return &oauthex.AuthServerMeta{
			Issuer:                                     baseURL,
			AuthorizationEndpoint:                      baseURL + "/authorize",
			TokenEndpoint:                              baseURL + "/api/oauth/token",
			RegistrationEndpoint:                       baseURL + "/api/oauth/register",
			ResponseTypesSupported:                     []string{"code"},
			GrantTypesSupported:                        []string{"authorization_code"},
			CodeChallengeMethodsSupported:              []string{"S256"},
			TokenEndpointAuthMethodsSupported:          []string{"none"},
			ScopesSupported:                            supportedScopes,
			ClientIDMetadataDocumentSupported:          true,
			AuthorizationResponseIssParameterSupported: true,
		}
	}).ServeHTTP(w, r)
}

// ── Dynamic Client Registration (RFC 7591) ──────────────────────────────────

// HandleClientRegistration processes public client auto-registration (RFC 7591).
func (a *AuthServer) HandleClientRegistration(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}

	var req oauthex.ClientRegistrationMetadata
	r.Body = http.MaxBytesReader(w, r.Body, authutil.MaxCIMDResponseBytes)
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid client registration payload", http.StatusBadRequest)
		return
	}
	if err := authutil.ValidatePublicClientRegistration(&req, nil); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	clientID := "mcp-client-" + uuid.New().String()
	client := RegisteredClient{
		ClientID:     clientID,
		ClientName:   req.ClientName,
		RedirectURIs: req.RedirectURIs,
		IssuedAt:     time.Now().Unix(),
	}

	a.storeClient(client)

	a.reqLogger(r).Info("registered public OAuth client",
		"event", "dcr_registered",
		"client_id", clientID,
		"redirect_uri_count", len(client.RedirectURIs),
	)

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(client)
}

func (a *AuthServer) storeClient(client RegisteredClient) {
	a.clientsMu.Lock()
	defer a.clientsMu.Unlock()
	if existing, ok := a.clients[client.ClientID]; ok {
		existing.Value = client
		a.clientOrder.MoveToBack(existing)
		return
	}
	a.evictClientsIfFullLocked()
	a.clients[client.ClientID] = a.clientOrder.PushBack(client)
}

func (a *AuthServer) evictClientsIfFullLocked() {
	for len(a.clients) >= maxRegisteredClients {
		front := a.clientOrder.Front()
		if front == nil {
			return
		}
		oldest := front.Value.(RegisteredClient)
		a.clientOrder.Remove(front)
		delete(a.clients, oldest.ClientID)
	}
}

func (a *AuthServer) storeAuthCode(authCode AuthCode, now time.Time) {
	a.authCodesMu.Lock()
	defer a.authCodesMu.Unlock()
	if existing, ok := a.authCodes[authCode.Code]; ok {
		a.authCodeOrder.Remove(existing)
		delete(a.authCodes, authCode.Code)
	}
	a.evictAuthCodesIfFullLocked(now)
	if front := a.authCodeOrder.Front(); front != nil && authCode.ExpiresAt.Before(front.Value.(AuthCode).ExpiresAt) {
		a.authCodes[authCode.Code] = a.authCodeOrder.PushFront(authCode)
		return
	}
	a.authCodes[authCode.Code] = a.authCodeOrder.PushBack(authCode)
}

func (a *AuthServer) evictAuthCodesIfFullLocked(now time.Time) {
	if len(a.authCodes) < maxPendingAuthCodes {
		return
	}
	for front := a.authCodeOrder.Front(); front != nil; {
		next := front.Next()
		entry := front.Value.(AuthCode)
		if !now.After(entry.ExpiresAt) {
			break
		}
		a.authCodeOrder.Remove(front)
		delete(a.authCodes, entry.Code)
		front = next
	}
	for len(a.authCodes) >= maxPendingAuthCodes {
		front := a.authCodeOrder.Front()
		if front == nil {
			return
		}
		oldest := front.Value.(AuthCode)
		a.authCodeOrder.Remove(front)
		delete(a.authCodes, oldest.Code)
	}
}

func (a *AuthServer) consumeAuthCode(code string) (AuthCode, bool) {
	a.authCodesMu.Lock()
	defer a.authCodesMu.Unlock()
	elem, exists := a.authCodes[code]
	if !exists {
		return AuthCode{}, false
	}
	a.authCodeOrder.Remove(elem)
	delete(a.authCodes, code) // One-time use
	return elem.Value.(AuthCode), true
}

// ── Authorization & Consent (RFC 7636 PKCE + CIMD) ──────────────────────────

// HandleAuthorize validates the client (DCR or SSRF-safe CIMD), verifies PKCE S256
// parameters, and issues an ephemeral authorization code with RFC 9207 iss binding.
//
// Demo auto-approval is refused with 501 Not Implemented unless
// ALLOW_DEMO_AUTHORIZE=true is explicitly set, or K_SERVICE is unset and the
// request originates from a local loopback client and host.
func (a *AuthServer) HandleAuthorize(w http.ResponseWriter, r *http.Request) {
	if !a.allowDemoAuthorize(r) {
		http.Error(w, "Interactive user authentication and consent are not configured; integrate an identity provider before exposing /authorize", http.StatusNotImplemented)
		return
	}

	authReq, err := authutil.ParseAuthorizeRequest(r.URL.Query())
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	client, err := a.resolveClient(r.Context(), authReq.ClientID)
	if err != nil {
		a.reqLogger(r).Warn("rejected OAuth client", "client_id", authReq.ClientID, "error", err)
		http.Error(w, "Unknown or invalid OAuth client", http.StatusBadRequest)
		return
	}
	if !authutil.ClientAllowsRedirectURI(client.RedirectURIs, authReq.RedirectURI) {
		http.Error(w, "redirect_uri is not registered for this client", http.StatusBadRequest)
		return
	}

	if authReq.Resource != "" && !a.isAllowedResource(r, authReq.Resource) {
		http.Error(w, "Requested resource is not served by this MCP server", http.StatusBadRequest)
		return
	}

	now := time.Now()
	code := "code-" + uuid.New().String()
	authCode := AuthCode{
		Code:                code,
		ClientID:            authReq.ClientID,
		RedirectURI:         authReq.RedirectURI,
		CodeChallenge:       authReq.CodeChallenge,
		CodeChallengeMethod: authReq.CodeChallengeMethod,
		Resource:            authReq.Resource,
		Scope:               authReq.Scope,
		UserID:              "developer@example.com",
		ExpiresAt:           now.Add(defaultAuthCodeTTL),
	}

	a.storeAuthCode(authCode, now)

	redirectLocation, err := authutil.BuildAuthorizationRedirect(authReq.RedirectURI, code, authReq.State, a.baseURL(r))
	if err != nil {
		http.Error(w, "Invalid redirect_uri", http.StatusBadRequest)
		return
	}

	http.Redirect(w, r, redirectLocation, http.StatusFound)
}

func (a *AuthServer) allowDemoAuthorize(r *http.Request) bool {
	if os.Getenv("ALLOW_DEMO_AUTHORIZE") == "true" {
		return true
	}
	if strings.TrimSpace(os.Getenv("K_SERVICE")) != "" {
		return false
	}
	if r == nil || !netsec.IsLoopbackBind(r.Host) {
		return false
	}
	addr, err := netip.ParseAddr(netsec.ClientIP(r, a.proxyHops()))
	return err == nil && addr.IsLoopback()
}

func (a *AuthServer) isAllowedResource(r *http.Request, resource string) bool {
	baseURL := a.baseURL(r)
	if baseURL == "" {
		return false
	}
	return authutil.MatchesAnyResource([]string{resource}, baseURL+"/mcp", baseURL+"/sse", baseURL)
}

func (a *AuthServer) resolveClient(ctx context.Context, clientID string) (RegisteredClient, error) {
	a.clientsMu.RLock()
	elem, ok := a.clients[clientID]
	var client RegisteredClient
	if ok {
		client = elem.Value.(RegisteredClient)
	}
	a.clientsMu.RUnlock()
	if ok {
		return client, nil
	}

	if strings.HasPrefix(clientID, "https://") {
		return a.cimdCache.Resolve(ctx, clientID)
	}

	return RegisteredClient{}, fmt.Errorf("client %q is not registered", clientID)
}

// HandleTokenExchange exchanges authorization code + PKCE verifier for a signed stateless JWT.
func (a *AuthServer) HandleTokenExchange(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, authutil.MaxCIMDResponseBytes)
	if err := r.ParseForm(); err != nil {
		authutil.WriteOAuthError(w, http.StatusBadRequest, "invalid_request", "Malformed token request body")
		return
	}

	grantType := r.FormValue("grant_type")
	if grantType != "authorization_code" {
		authutil.WriteOAuthError(w, http.StatusBadRequest, "unsupported_grant_type", "grant_type must be authorization_code")
		return
	}

	code := r.FormValue("code")
	codeVerifier := r.FormValue("code_verifier")
	redirectURI := r.FormValue("redirect_uri")
	clientID := r.FormValue("client_id")
	resource := r.FormValue("resource")

	if code == "" || clientID == "" || redirectURI == "" {
		authutil.WriteOAuthError(w, http.StatusBadRequest, "invalid_request", "code, client_id, and redirect_uri are required")
		return
	}
	if !authutil.IsValidPKCEVerifier(codeVerifier) {
		authutil.WriteOAuthError(w, http.StatusBadRequest, "invalid_grant", "PKCE code_verifier must be 43 to 128 unreserved RFC 7636 characters")
		return
	}

	authCode, exists := a.consumeAuthCode(code)

	if !exists || time.Now().After(authCode.ExpiresAt) {
		authutil.WriteOAuthError(w, http.StatusBadRequest, "invalid_grant", "Authorization code invalid or expired")
		return
	}
	if clientID != authCode.ClientID {
		authutil.WriteOAuthError(w, http.StatusBadRequest, "invalid_grant", "client_id mismatch")
		return
	}
	if !authutil.ValidateRedirectURI(authCode.RedirectURI, redirectURI) {
		authutil.WriteOAuthError(w, http.StatusBadRequest, "invalid_grant", "Redirect URI mismatch")
		return
	}

	if !authutil.VerifyPKCEVerifier(codeVerifier, authCode.CodeChallenge) {
		authutil.WriteOAuthError(w, http.StatusBadRequest, "invalid_grant", "PKCE code verification failed")
		return
	}

	// Enforce RFC 8707 resource consistency and restrict audience to this server.
	effectiveResource := authCode.Resource
	if resource != "" {
		if !a.isAllowedResource(r, resource) {
			authutil.WriteOAuthError(w, http.StatusBadRequest, "invalid_target", "Requested resource is not served by this MCP server")
			return
		}
		if effectiveResource != "" && !oauthex.MatchesResource([]string{effectiveResource}, resource) {
			authutil.WriteOAuthError(w, http.StatusBadRequest, "invalid_target", "Requested resource does not match authorization grant")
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
		authutil.WriteOAuthError(w, http.StatusInternalServerError, "server_error", "Failed to generate token")
		return
	}

	a.reqLogger(r).Info("issued access token",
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

// GenerateAccessToken creates a signed HS256 JWT v5 access token for a specific user ID.
func (a *AuthServer) GenerateAccessToken(userID string, scopes []string, duration time.Duration) (string, error) {
	resource := a.serverName
	if a.publicBaseURL != "" {
		resource = a.publicBaseURL + "/mcp"
	}
	return a.GenerateAccessTokenForResource(userID, scopes, duration, a.serverName, resource)
}

// GenerateAccessTokenForResource creates a signed HS256 JWT v5 access token bound
// to an RFC 8707 resource audience.
func (a *AuthServer) GenerateAccessTokenForResource(userID string, scopes []string, duration time.Duration, issuer, resource string) (string, error) {
	if issuer == "" {
		return "", errors.New("issuer must be non-empty")
	}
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
