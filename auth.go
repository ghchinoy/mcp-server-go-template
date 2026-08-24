package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v4"
	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// AuthServer manages OAuth 2.1 metadata discovery, Dynamic Client Registration (DCR),
// authorization code generation with PKCE, and stateless JWT token issuance.
//
// In this template, ephemeral authorization codes and registered clients live in memory.
// For production multi-instance Cloud Run deployments, swap the stores for Firestore/PostgreSQL/Redis.
type AuthServer struct {
	mu           sync.RWMutex
	signingKey   []byte
	serverName   string
	authCodes    map[string]AuthCode
	clients      map[string]RegisteredClient
	allowedUsers map[string]bool
}

type AuthCode struct {
	Code                string
	ClientID            string
	RedirectURI         string
	CodeChallenge       string
	CodeChallengeMethod string
	UserID              string
	ExpiresAt           time.Time
}

type RegisteredClient struct {
	ClientID     string   `json:"client_id"`
	ClientName   string   `json:"client_name,omitempty"`
	RedirectURIs []string `json:"redirect_uris"`
	IssuedAt     int64    `json:"client_id_issued_at"`
}

func NewAuthServer(serverName string) *AuthServer {
	signingKey := []byte(os.Getenv("JWT_SIGNING_KEY"))
	if len(signingKey) == 0 {
		signingKey = []byte("template-development-signing-key-32bytes!")
	}

	return &AuthServer{
		signingKey:   signingKey,
		serverName:   serverName,
		authCodes:    make(map[string]AuthCode),
		clients:      make(map[string]RegisteredClient),
		allowedUsers: map[string]bool{"developer@example.com": true},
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
	case []interface{}:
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
		fields := strings.Fields(v)
		for _, s := range fields {
			if s == requiredScope || s == "*" {
				return true
			}
		}
	}
	return false
}

// RequireScope is a generic type-safe decorator that gates individual MCP tool handlers
// behind a specific required OAuth scope (Principle of Least Privilege).
func RequireScope[In, Out any](
	requiredScope string,
	handler func(context.Context, *mcp.CallToolRequest, In) (*mcp.CallToolResult, Out, error),
) func(context.Context, *mcp.CallToolRequest, In) (*mcp.CallToolResult, Out, error) {
	return func(ctx context.Context, req *mcp.CallToolRequest, args In) (*mcp.CallToolResult, Out, error) {
		claims, ok := ClaimsFromContext(ctx)
		if !ok || !HasScope(claims, requiredScope) {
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

// ── Ingress Middleware: Stateless JWT Validation ────────────────────────────

// RequireBearer gates downstream HTTP handlers behind a valid HMAC-SHA256 signed Bearer JWT.
func (a *AuthServer) RequireBearer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tokenStr := ""
		authHeader := r.Header.Get("Authorization")
		if strings.HasPrefix(authHeader, "Bearer ") {
			tokenStr = strings.TrimPrefix(authHeader, "Bearer ")
		}

		// Allow fallback to query param (helpful for SSE connection establishment in some browsers)
		if tokenStr == "" {
			tokenStr = r.URL.Query().Get("token")
		}

		if tokenStr == "" {
			a.respondUnauthorized(w, r, "missing_token", "Access token is required")
			return
		}

		token, err := jwt.Parse(tokenStr, func(token *jwt.Token) (interface{}, error) {
			if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
				return nil, fmt.Errorf("unexpected signing method: %v", token.Header["alg"])
			}
			return a.signingKey, nil
		})

		if err != nil || !token.Valid {
			a.respondUnauthorized(w, r, "invalid_token", "Access token is invalid or expired")
			return
		}

		// Stash validated claims into request context for per-tool downstream checks
		if claims, ok := token.Claims.(jwt.MapClaims); ok {
			r = r.WithContext(ContextWithClaims(r.Context(), claims))
		}

		next.ServeHTTP(w, r)
	})
}

func (a *AuthServer) respondUnauthorized(w http.ResponseWriter, r *http.Request, errCode, errDesc string) {
	baseURL := requestBaseURL(r)
	authServerURL := baseURL + "/.well-known/oauth-authorization-server"
	w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer error="%s", error_description="%s", resource_metadata="%s"`, errCode, errDesc, authServerURL))
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusUnauthorized)
	_ = json.NewEncoder(w).Encode(map[string]string{
		"error":             errCode,
		"error_description": errDesc,
	})
}

// ── OAuth 2.1 Discovery Endpoints ───────────────────────────────────────────

// HandleProtectedResourceMetadata serves RFC 9728 Protected Resource Metadata.
func (a *AuthServer) HandleProtectedResourceMetadata(w http.ResponseWriter, r *http.Request) {
	baseURL := requestBaseURL(r)
	meta := map[string]any{
		"resource":               baseURL + "/sse",
		"authorization_servers": []string{baseURL},
		"scopes_supported":       []string{"tools:read", "tools:execute"},
		"bearer_methods_supported": []string{"header", "query"},
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	_ = json.NewEncoder(w).Encode(meta)
}

// HandleAuthServerMetadata serves RFC 8414 OAuth 2.0 Authorization Server Metadata.
func (a *AuthServer) HandleAuthServerMetadata(w http.ResponseWriter, r *http.Request) {
	baseURL := requestBaseURL(r)
	meta := map[string]any{
		"issuer":                                baseURL,
		"authorization_endpoint":                baseURL + "/authorize",
		"token_endpoint":                        baseURL + "/api/oauth/token",
		"registration_endpoint":                 baseURL + "/api/oauth/register",
		"response_types_supported":             []string{"code"},
		"grant_types_supported":                []string{"authorization_code"},
		"code_challenge_methods_supported":     []string{"S256"},
		"token_endpoint_auth_methods_supported": []string{"none"},
		"scopes_supported":                     []string{"tools:read", "tools:execute"},
		"client_id_metadata_document_supported": true,
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	_ = json.NewEncoder(w).Encode(meta)
}

// ── Dynamic Client Registration (RFC 7591) ──────────────────────────────────

// HandleClientRegistration processes public client auto-registration (used by Gemini Spark).
func (a *AuthServer) HandleClientRegistration(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		RedirectURIs []string `json:"redirect_uris"`
		ClientName   string   `json:"client_name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.RedirectURIs) == 0 {
		http.Error(w, "Invalid client registration payload", http.StatusBadRequest)
		return
	}

	clientID := "mcp-client-" + uuid.New().String()
	client := RegisteredClient{
		ClientID:     clientID,
		ClientName:   req.ClientName,
		RedirectURIs: req.RedirectURIs,
		IssuedAt:     time.Now().Unix(),
	}

	a.mu.Lock()
	a.clients[clientID] = client
	a.mu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(client)
}

// ── Authorization & Consent (RFC 7636 PKCE) ─────────────────────────────────

// HandleAuthorize serves the user consent and authorization code issuance.
func (a *AuthServer) HandleAuthorize(w http.ResponseWriter, r *http.Request) {
	clientID := r.URL.Query().Get("client_id")
	redirectURI := r.URL.Query().Get("redirect_uri")
	state := r.URL.Query().Get("state")
	codeChallenge := r.URL.Query().Get("code_challenge")
	codeChallengeMethod := r.URL.Query().Get("code_challenge_method")

	if clientID == "" || redirectURI == "" || codeChallenge == "" {
		http.Error(w, "Missing required OAuth parameters (client_id, redirect_uri, code_challenge)", http.StatusBadRequest)
		return
	}

	// In this template, generate an authorization code directly
	code := "code-" + uuid.New().String()
	authCode := AuthCode{
		Code:                code,
		ClientID:            clientID,
		RedirectURI:         redirectURI,
		CodeChallenge:       codeChallenge,
		CodeChallengeMethod: codeChallengeMethod,
		UserID:              "developer@example.com",
		ExpiresAt:           time.Now().Add(5 * time.Minute),
	}

	a.mu.Lock()
	a.authCodes[code] = authCode
	a.mu.Unlock()

	// Redirect back to client with code and state
	targetURL := fmt.Sprintf("%s?code=%s", redirectURI, url.QueryEscape(code))
	if state != "" {
		targetURL += fmt.Sprintf("&state=%s", url.QueryEscape(state))
	}
	http.Redirect(w, r, targetURL, http.StatusFound)
}

// HandleTokenExchange exchanges authorization code + PKCE verifier for a signed stateless JWT.
func (a *AuthServer) HandleTokenExchange(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}

	_ = r.ParseForm()
	code := r.FormValue("code")
	codeVerifier := r.FormValue("code_verifier")
	redirectURI := r.FormValue("redirect_uri")

	a.mu.Lock()
	authCode, exists := a.authCodes[code]
	if exists {
		delete(a.authCodes, code) // One-time use
	}
	a.mu.Unlock()

	if !exists || time.Now().After(authCode.ExpiresAt) {
		http.Error(w, `{"error":"invalid_grant","error_description":"Authorization code invalid or expired"}`, http.StatusBadRequest)
		return
	}

	if redirectURI != "" && !validateRedirectURI(authCode.RedirectURI, redirectURI) {
		http.Error(w, `{"error":"invalid_grant","error_description":"Redirect URI mismatch"}`, http.StatusBadRequest)
		return
	}

	// Verify PKCE S256 verifier
	if authCode.CodeChallenge != "" {
		h := sha256.Sum256([]byte(codeVerifier))
		computedChallenge := base64.RawURLEncoding.EncodeToString(h[:])
		if computedChallenge != authCode.CodeChallenge {
			http.Error(w, `{"error":"invalid_grant","error_description":"PKCE code verification failed"}`, http.StatusBadRequest)
			return
		}
	}

	// Generate Stateless HMAC-SHA256 Access Token (valid for 1 hour)
	token, err := a.GenerateAccessToken(authCode.UserID, []string{"tools:read", "tools:execute"}, 1*time.Hour)
	if err != nil {
		http.Error(w, "Failed to generate token", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"access_token": token,
		"token_type":   "Bearer",
		"expires_in":   3600,
		"scope":        "tools:read tools:execute",
	})
}

// GenerateAccessToken creates a signed JWT for a specific user ID.
func (a *AuthServer) GenerateAccessToken(userID string, scopes []string, duration time.Duration) (string, error) {
	claims := jwt.MapClaims{
		"sub":    userID,
		"scopes": scopes,
		"exp":    time.Now().Add(duration).Unix(),
		"iat":    time.Now().Unix(),
		"type":   "access",
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString(a.signingKey)
}

// ── SSRF-Safe Dynamic Client Validation Dialer ──────────────────────────────

// SafeHTTPClient returns an HTTP client configured with dialer checks that block
// private, loopback, and link-local IP addresses when resolving remote metadata documents.
func SafeHTTPClient() *http.Client {
	return &http.Client{
		Timeout: 5 * time.Second,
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

				for _, ip := range ips {
					if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsUnspecified() {
						return nil, fmt.Errorf("connection to private/loopback IP blocked by SSRF defense: %s", ip)
					}
				}

				dialer := net.Dialer{Timeout: 3 * time.Second}
				return dialer.DialContext(ctx, network, net.JoinHostPort(ips[0].String(), port))
			},
		},
	}
}

func requestBaseURL(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
		scheme = "https"
	}
	host := r.Host
	if xfh := r.Header.Get("X-Forwarded-Host"); xfh != "" {
		host = xfh
	}
	return scheme + "://" + host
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

	// RFC 8252 loopback matching: host can be localhost or 127.0.0.1 on any port as long as path matches.
	isLoopback := func(h string) bool {
		hostname := strings.Split(h, ":")[0]
		return hostname == "localhost" || hostname == "127.0.0.1" || hostname == "::1"
	}

	if isLoopback(expURL.Host) && isLoopback(actURL.Host) {
		return expURL.Path == actURL.Path
	}
	return false
}
