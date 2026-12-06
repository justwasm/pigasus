package netproxy

import "strings"

// parseWindowsProxyServer turns the registry's ProxyServer value into one
// proxy URL.
//
// The value is either "host:port" (one proxy for every scheme) or a
// per-scheme list such as
//
//	http=proxy:8080;https=proxy:8443;ftp=proxy:21
//
// An http-only entry is still used for https requests: a proxy that serves
// HTTP CONNECT can carry a TLS stream, and the alternative is a direct
// connection that the network drops.
func parseWindowsProxyServer(server string) string {
	server = strings.TrimSpace(server)
	if server == "" {
		return ""
	}
	if !strings.Contains(server, "=") {
		return windowsProxyURL(server)
	}
	byScheme := map[string]string{}
	for _, part := range strings.Split(server, ";") {
		scheme, addr, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		byScheme[strings.ToLower(strings.TrimSpace(scheme))] = strings.TrimSpace(addr)
	}
	for _, scheme := range []string{"https", "http"} {
		if addr := byScheme[scheme]; addr != "" {
			return windowsProxyURL(addr)
		}
	}
	return ""
}

func windowsProxyURL(addr string) string {
	if strings.Contains(addr, "://") {
		return addr
	}
	if !strings.Contains(addr, ":") {
		addr += ":80"
	}
	return "http://" + addr
}
