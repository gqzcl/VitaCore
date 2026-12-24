package httpauth

import (
	"context"
	"crypto/subtle"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
)

// OriginAllowed reports whether origin matches an entry in allowedOrigins.
// Bare loopback origins (localhost, 127.0.0.1, [::1] without a port) permit any port on the same scheme and host.
func OriginAllowed(origin string, allowedOrigins []string) bool {
	actual := ParseOrigin(origin)
	if actual == nil {
		return false
	}
	for _, value := range allowedOrigins {
		allowed := ParseOrigin(value)
		if allowed == nil || actual.Scheme != allowed.Scheme ||
			!strings.EqualFold(actual.Hostname(), allowed.Hostname()) {
			continue
		}
		if actual.Port() == allowed.Port() {
			return true
		}
		switch strings.ToLower(allowed.Hostname()) {
		case "localhost", "127.0.0.1", "::1":
			if allowed.Port() == "" {
				return true
			}
		}
	}
	return false
}

// ParseOrigin validates an HTTP/HTTPS origin string without path, query, fragment, or user info.
func ParseOrigin(value string) *url.URL {
	if strings.ContainsAny(value, "*, \t\r\n#%") {
		return nil
	}
	u, err := url.Parse(value)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
		u.User != nil || u.Path != "" || u.ForceQuery || u.RawQuery != "" ||
		strings.HasSuffix(u.Host, ":") {
		return nil
	}
	host := u.Hostname()
	if strings.HasPrefix(u.Host, "[") {
		addr, err := netip.ParseAddr(host)
		if err != nil || !addr.Is6() {
			return nil
		}
	} else if strings.Contains(host, ":") {
		return nil
	}
	if port := u.Port(); port != "" {
		if _, err := strconv.ParseUint(port, 10, 16); err != nil {
			return nil
		}
	}
	return u
}

// RequestCredentials extracts API key candidates from X-Admin-Api-Key, X-Memory-Api-Key, and Authorization Bearer headers.
func RequestCredentials(headers http.Header) []string {
	credentials := append([]string{}, headers.Values("X-Admin-Api-Key")...)
	credentials = append(credentials, headers.Values("X-Memory-Api-Key")...)
	for _, value := range headers.Values("Authorization") {
		scheme, token, ok := strings.Cut(value, " ")
		if ok && strings.EqualFold(scheme, "Bearer") {
			credentials = append(credentials, strings.TrimSpace(token))
		}
	}
	return credentials
}

// CredentialsMatch compares key against every candidate using constant-time equality.
func CredentialsMatch(credentials []string, key string) bool {
	for _, credential := range credentials {
		if subtle.ConstantTimeCompare([]byte(credential), []byte(key)) == 1 {
			return true
		}
	}
	return false
}

type oauthClientKey struct{}

// WithOAuthClientID records the registered client of a validated access
// token for this request only. Never populate it from client headers.
func WithOAuthClientID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, oauthClientKey{}, id)
}

func OAuthClientID(ctx context.Context) string {
	id, _ := ctx.Value(oauthClientKey{}).(string)
	return id
}
