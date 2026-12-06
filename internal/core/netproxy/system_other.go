//go:build !darwin && !windows

package netproxy

// readSystemProxy has no platform source on Linux and the BSDs: their
// settings live in environment variables and desktop-session databases
// that have no single answer, and http.ProxyFromEnvironment already reads
// the environment. Returning "" means "no system proxy", not "proxy off".
func readSystemProxy() string {
	return ""
}
