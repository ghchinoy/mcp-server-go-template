package main

import (
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	defaultMaxRateLimitEntries = 4096
	staleBucketAge             = 5 * time.Minute
	maxMCPRequestBodyBytes     = 4 << 20 // 4 MiB ceiling for MCP ingress bodies
	maxOAuthRequestBodyBytes   = 64 << 10
	maxRegisteredClients       = 4096
	maxPendingAuthCodes        = 4096
)

var trustedProxyHops atomic.Int64

func setTrustedProxyHops(hops int) {
	if hops < 0 {
		hops = 0
	}
	trustedProxyHops.Store(int64(hops))
}

func parseTrustedProxyHops(raw string) (int, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("invalid TRUSTED_PROXY_HOPS %q: must be a non-negative integer", raw)
	}
	return n, nil
}

// clientIP extracts the caller IP address. When TRUSTED_PROXY_HOPS is 0 (default),
// X-Forwarded-For is ignored and r.RemoteAddr is parsed directly. When
// TRUSTED_PROXY_HOPS is N > 0, X-Forwarded-For entries are split on commas and
// the N-th entry from the right is validated with net.ParseIP, preventing clients
// from spoofing leftmost X-Forwarded-For entries to bypass rate limits.
func clientIP(r *http.Request) string {
	return clientIPWithHops(r, int(trustedProxyHops.Load()))
}

func clientIPWithHops(r *http.Request, hops int) string {
	if hops > 0 {
		var parts []string
		for _, hdr := range r.Header.Values("X-Forwarded-For") {
			for part := range strings.SplitSeq(hdr, ",") {
				parts = append(parts, strings.TrimSpace(part))
			}
		}
		if len(parts) >= hops {
			candidate := parts[len(parts)-hops]
			if ip := net.ParseIP(candidate); ip != nil {
				return ip.String()
			}
		}
	}
	return remoteAddrIP(r.RemoteAddr)
}

func remoteAddrIP(remoteAddr string) string {
	raw := strings.TrimSpace(remoteAddr)
	if raw == "" {
		return "unknown"
	}
	host := raw
	if h, _, err := net.SplitHostPort(raw); err == nil && h != "" {
		host = strings.TrimSpace(h)
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.String()
	}
	return "unknown"
}

type tokenBucket struct {
	tokens float64
	last   time.Time
}

// ipRateLimiter is a zero-dependency bounded per-IP token bucket limiter.
// Bounded capacity prevents spoofed-IP floods from exhausting container memory.
type ipRateLimiter struct {
	mu           sync.Mutex
	refillPerSec float64
	burst        float64
	maxEntries   int
	now          func() time.Time
	buckets      map[string]*tokenBucket
}

func newIPRateLimiter(refillPerSec, burst float64, maxEntries int) *ipRateLimiter {
	if maxEntries <= 0 {
		maxEntries = defaultMaxRateLimitEntries
	}
	return &ipRateLimiter{
		refillPerSec: refillPerSec,
		burst:        burst,
		maxEntries:   maxEntries,
		now:          time.Now,
		buckets:      make(map[string]*tokenBucket),
	}
}

func (l *ipRateLimiter) allow(ip string) bool {
	if l == nil || l.burst <= 0 {
		return true
	}
	if ip == "" {
		ip = "unknown"
	}
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()

	b, ok := l.buckets[ip]
	if !ok {
		if len(l.buckets) >= l.maxEntries {
			l.evictLocked(now)
		}
		l.buckets[ip] = &tokenBucket{tokens: l.burst - 1, last: now}
		return true
	}

	elapsed := now.Sub(b.last).Seconds()
	if elapsed > 0 {
		b.tokens += elapsed * l.refillPerSec
		if b.tokens > l.burst {
			b.tokens = l.burst
		}
		b.last = now
	}
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

func (l *ipRateLimiter) evictLocked(now time.Time) {
	cutoff := now.Add(-staleBucketAge)
	for k, b := range l.buckets {
		if b.last.Before(cutoff) {
			delete(l.buckets, k)
		}
	}
	if len(l.buckets) < l.maxEntries {
		return
	}
	// Still at capacity: drop the single oldest entry.
	var oldestKey string
	var oldestTime time.Time
	for k, b := range l.buckets {
		if oldestKey == "" || b.last.Before(oldestTime) {
			oldestKey = k
			oldestTime = b.last
		}
	}
	if oldestKey != "" {
		delete(l.buckets, oldestKey)
	}
}

func (l *ipRateLimiter) wrap(bucketName string, retryAfterSec int, next http.Handler) http.Handler {
	if l == nil {
		return next
	}
	retryAfter := strconv.Itoa(max(retryAfterSec, 1))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !l.allow(clientIP(r)) {
			requestLogger(r).Warn("rate limit exceeded",
				"event", "rate_limited",
				"bucket", bucketName,
			)
			w.Header().Set("Retry-After", retryAfter)
			http.Error(w, "Too many requests; please retry shortly", http.StatusTooManyRequests)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (l *ipRateLimiter) wrapFunc(bucketName string, retryAfterSec int, next http.HandlerFunc) http.HandlerFunc {
	return l.wrap(bucketName, retryAfterSec, next).ServeHTTP
}

// rateLimiters holds per-endpoint bounded token buckets tuned so unauthenticated
// OAuth endpoints stay tightly protected while MCP ingress accommodates legitimate
// 30-50x parallel agent tool fan-outs without false 429s.
type rateLimiters struct {
	dcr   *ipRateLimiter
	oauth *ipRateLimiter
	mcp   *ipRateLimiter
}

func defaultRateLimiters() *rateLimiters {
	return &rateLimiters{
		// 10 registrations/hour sustained, burst of 5 per IP.
		dcr: newIPRateLimiter(10.0/3600.0, 5, defaultMaxRateLimitEntries),
		// 1 request/second sustained, burst of 15 per IP for /authorize and /api/oauth/token.
		oauth: newIPRateLimiter(1.0, 15, defaultMaxRateLimitEntries),
		// 20 requests/second sustained, burst of 100 per IP for parallel agent fan-outs.
		mcp: newIPRateLimiter(20.0, 100, defaultMaxRateLimitEntries),
	}
}

func limitRequestBody(maxBytes int64, next http.Handler) http.Handler {
	if maxBytes <= 0 {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Body != nil {
			r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
		}
		next.ServeHTTP(w, r)
	})
}
