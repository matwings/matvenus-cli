package api

import (
	"net"
	"net/url"
	"strconv"
	"strings"
)

// NormalizeOrigin defines one identity for configuration and future credential
// scoping without DNS lookup or network IO.
func NormalizeOrigin(address string, localHTTP bool) (string, *Error) {
	invalid := func() (string, *Error) {
		return "", Local("CLI_CONFIG_ERROR", "API URL must be an HTTPS origin without credentials, path, query or fragment", 2)
	}
	u, err := url.Parse(address)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || (u.Path != "" && u.Path != "/") || u.Opaque != "" {
		return invalid()
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	for _, r := range host {
		if r > 127 || r <= 32 || r == '%' {
			return invalid()
		}
	}
	if host == "" {
		return invalid()
	}
	ip := net.ParseIP(host)
	if strings.Contains(host, ":") && ip == nil {
		return invalid()
	}
	if ip != nil {
		host = ip.String()
	}
	if scheme != "https" && !(scheme == "http" && localHTTP && (host == "localhost" || (ip != nil && ip.IsLoopback()))) {
		return "", Local("CLI_CONFIG_ERROR", "HTTPS is required; local HTTP needs explicit development configuration", 2)
	}
	port := u.Port()
	if port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return invalid()
		}
		port = strconv.Itoa(n)
		if (scheme == "https" && port == "443") || (scheme == "http" && port == "80") {
			port = ""
		}
	}
	authority := host
	if port != "" {
		authority = net.JoinHostPort(host, port)
	} else if strings.Contains(host, ":") {
		authority = "[" + host + "]"
	}
	return scheme + "://" + authority, nil
}
