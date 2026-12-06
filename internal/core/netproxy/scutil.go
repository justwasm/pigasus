package netproxy

import (
	"strconv"
	"strings"
)

// parseScutilProxy extracts the proxy from `scutil --proxy` output.
//
// A macOS proxy dictionary looks like this (the order is not stable, and
// disabled entries may be absent entirely):
//
//	<dictionary> {
//	  ExceptionsList : <array> {
//	    0 : *.local
//	    1 : 169.254/16
//	  }
//	  HTTPEnable : 1
//	  HTTPPort : 6152
//	  HTTPProxy : 127.0.0.1
//	  HTTPSEnable : 1
//	  HTTPSPort : 6152
//	  HTTPSProxy : 127.0.0.1
//	  SOCKSEnable : 0
//	}
//
// HTTPS is preferred: every endpoint the CLI talks to is https. HTTP is the
// fallback for a network that only configured the plain one.
func parseScutilProxy(out string) string {
	values := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		if key == "" || strings.Contains(key, " ") {
			continue
		}
		values[key] = strings.TrimSpace(value)
	}
	if url := scutilProxyURL(values, "HTTPS"); url != "" {
		return url
	}
	return scutilProxyURL(values, "HTTP")
}

func scutilProxyURL(values map[string]string, scheme string) string {
	if values[scheme+"Enable"] != "1" {
		return ""
	}
	host := values[scheme+"Proxy"]
	if host == "" {
		return ""
	}
	port := values[scheme+"Port"]
	if port == "" {
		port = "80"
	} else if n, err := strconv.Atoi(port); err != nil || n <= 0 || n > 65535 {
		return ""
	}
	if strings.Contains(host, ":") && !strings.HasPrefix(host, "[") {
		// IPv6 literal.
		host = "[" + host + "]"
	}
	return "http://" + host + ":" + port
}
