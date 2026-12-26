package httpapi

import (
	"net"
	"net/http"
	"net/url"
	"strings"
)

// LoopbackAddress accepts an explicit local listener, not wildcard interfaces.
// The planner is a private desktop service and has no account authentication.
func LoopbackAddress(address string) bool {
	host, port, err := net.SplitHostPort(address)
	return err == nil && port != "" && localHost(host)
}
func localHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
func requestHostIsLocal(host string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		return localHost(h)
	}
	return localHost(strings.Trim(host, "[]"))
}

// LocalOnly rejects DNS-rebinding Host headers and cross-origin writes.
// It is applied at the real server entrypoint; internal handlers stay easy to test.
func LocalOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !requestHostIsLocal(r.Host) {
			writeError(w, http.StatusForbidden, "planner is only available on localhost")
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" {
			parsed, err := url.Parse(origin)
			if err != nil || parsed.Scheme != "http" || parsed.User != nil || !strings.EqualFold(parsed.Host, r.Host) || parsed.Path != "" || parsed.RawQuery != "" || parsed.Fragment != "" {
				writeError(w, http.StatusForbidden, "cross-origin requests are not allowed")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
