//go:build windows

package netproxy

import (
	"golang.org/x/sys/windows/registry"
)

// readSystemProxy reads Internet Options' proxy settings from the current
// user's registry hive.
//
// ProxyEnable is a DWORD. ProxyServer is either "host:port" (one proxy for
// every scheme) or a per-scheme list such as
//
//	http=proxy:8080;https=proxy:8443;ftp=proxy:21
//
// An http-only entry is still used for https requests: a proxy that serves
// HTTP CONNECT can carry a TLS stream, and the alternative is a direct
// connection that the network drops.
func readSystemProxy() string {
	key, err := registry.OpenKey(registry.CURRENT_USER,
		`Software\Microsoft\Windows\CurrentVersion\Internet Settings`, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer key.Close()

	enabled, _, err := key.GetIntegerValue("ProxyEnable")
	if err != nil || enabled == 0 {
		return ""
	}
	server, _, err := key.GetStringValue("ProxyServer")
	if err != nil {
		return ""
	}
	return parseWindowsProxyServer(server)
}
