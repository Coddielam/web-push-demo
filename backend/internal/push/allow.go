package push

import (
	"net"
	"net/url"
	"strings"
)

// Known push-service hosts. The API refuses any other subscription endpoint
// so a client cannot turn the notify call into a request to an internal address.
var knownHosts = []string{
	"fcm.googleapis.com",
	"push.services.mozilla.com",
	"push.apple.com",
	"notify.windows.com",
}

// EndpointAllowed reports whether endpoint is an https URL on a known push service.
func EndpointAllowed(endpoint string, extraHosts []string) bool {
	parsed, err := url.Parse(endpoint)
	if err != nil || parsed.Scheme != "https" || parsed.Hostname() == "" {
		return false
	}
	host := strings.ToLower(parsed.Hostname())
	if net.ParseIP(host) != nil {
		return false
	}
	if parsed.User != nil {
		return false
	}
	for _, allowed := range knownHosts {
		if hostMatches(host, allowed) {
			return true
		}
	}
	for _, allowed := range extraHosts {
		if hostMatches(host, strings.ToLower(strings.TrimSpace(allowed))) {
			return true
		}
	}
	return false
}

func hostMatches(host, allowed string) bool {
	if allowed == "" {
		return false
	}
	return host == allowed || strings.HasSuffix(host, "."+allowed)
}
