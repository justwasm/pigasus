package terminalapp

import (
	"os"
	"strings"
	"sync"

	"github.com/justwasm/pigasus/internal/infra/agyproxy"
)

// ProxyStarter starts an embedded proxy instance and returns its base URL
// (e.g. "http://127.0.0.1:12345") and a cleanup callback.
type ProxyStarter func() (baseURL string, cleanup func(), err error)

// ProxyController manages the embedded CloudCode proxy lifecycle and whether
// newly spawned shell tabs automatically receive CLOUD_CODE_URL.
type ProxyController struct {
	mu          sync.Mutex
	starter     ProxyStarter
	url         string
	externalURL string
	autoInject  bool
	startErr    string
	cleanup     func()
}

// NewProxyController creates a controller for `pigasus terminal`. Unless
// noProxy is true or CLOUD_CODE_URL is already set in the outer environment,
// it starts an embedded agyproxy immediately and enables shell auto-injection.
func NewProxyController(noProxy bool) *ProxyController {
	return NewProxyControllerWithStarter(noProxy, os.Getenv("CLOUD_CODE_URL"), startEmbeddedAgyProxy)
}

// NewProxyControllerWithStarter creates a ProxyController using a custom
// starter function (primarily for tests).
func NewProxyControllerWithStarter(noProxy bool, externalCloudCodeURL string, starter ProxyStarter) *ProxyController {
	if starter == nil {
		starter = startEmbeddedAgyProxy
	}
	ext := strings.TrimSpace(externalCloudCodeURL)
	c := &ProxyController{
		starter:     starter,
		externalURL: ext,
	}
	if !noProxy && ext == "" {
		_ = c.SetAutoInject(true)
	}
	return c
}

func startEmbeddedAgyProxy() (string, func(), error) {
	_, addr, cleanup, err := agyproxy.StartEmbedded()
	if err != nil {
		return "", nil, err
	}
	return "http://" + addr, cleanup, nil
}

// ConfigureProxy attaches a ProxyController to opts and syncs its shell
// environment onto backend.
func ConfigureProxy(opts *Options, backend Backend) {
	if opts == nil {
		return
	}
	if opts.Proxy == nil {
		opts.Proxy = NewProxyController(opts.NoProxy)
	}
	syncEnvToBackend(backend, opts.ExtraEnv, opts.Proxy)
}

// AutoInject reports whether newly created shell tabs receive CLOUD_CODE_URL.
func (c *ProxyController) AutoInject() bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.autoInject && c.url != ""
}

// URL returns the embedded proxy base URL, or "" if not started.
func (c *ProxyController) URL() string {
	if c == nil {
		return ""
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.url
}

// SetAutoInject enables or disables automatic CLOUD_CODE_URL injection for new
// shell tabs, lazily starting the embedded proxy when enabled for the first time.
func (c *ProxyController) SetAutoInject(on bool) error {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	if !on {
		c.autoInject = false
		c.mu.Unlock()
		return nil
	}
	if c.url != "" {
		c.autoInject = true
		c.startErr = ""
		c.mu.Unlock()
		return nil
	}
	starter := c.starter
	c.mu.Unlock()

	baseURL, cleanup, err := starter()

	c.mu.Lock()
	defer c.mu.Unlock()
	if err != nil {
		c.autoInject = false
		c.startErr = err.Error()
		return err
	}
	if c.url != "" {
		// Another caller started it concurrently; close the duplicate.
		if cleanup != nil {
			cleanup()
		}
		c.autoInject = true
		c.startErr = ""
		return nil
	}
	c.url = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	c.cleanup = cleanup
	c.autoInject = c.url != ""
	c.startErr = ""
	return nil
}

// Toggle flips shell auto-proxy injection on or off.
func (c *ProxyController) Toggle() error {
	return c.SetAutoInject(!c.AutoInject())
}

// ShellEnv returns the environment variables to inject into newly spawned
// shell tabs when auto-injection is active.
func (c *ProxyController) ShellEnv() []string {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.autoInject || c.url == "" {
		return nil
	}
	return []string{
		"CLOUD_CODE_URL=" + c.url,
		agyproxy.EnvTerminalProxy + "=" + c.url,
	}
}

// StatusLine returns a concise summary of the proxy state for the menu header.
func (c *ProxyController) StatusLine() string {
	if c == nil {
		return "off"
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case c.startErr != "":
		return "error (" + c.startErr + ")"
	case c.autoInject && c.url != "":
		return c.url + " (auto)"
	case c.url != "":
		return c.url + " (off)"
	case c.externalURL != "":
		return "external (" + c.externalURL + ")"
	default:
		return "off"
	}
}

// Close shuts down the embedded proxy if it was started.
func (c *ProxyController) Close() {
	if c == nil {
		return
	}
	c.mu.Lock()
	cleanup := c.cleanup
	c.cleanup = nil
	c.url = ""
	c.autoInject = false
	c.mu.Unlock()
	if cleanup != nil {
		cleanup()
	}
}

type envSetter interface {
	SetExtraEnv(env []string)
}

func syncEnvToBackend(backend Backend, baseEnv []string, proxy *ProxyController) {
	setter, ok := backend.(envSetter)
	if !ok || setter == nil {
		return
	}
	if proxy == nil && len(baseEnv) == 0 {
		return
	}
	combined := make([]string, 0, len(baseEnv)+2)
	combined = append(combined, baseEnv...)
	if proxy != nil {
		combined = append(combined, proxy.ShellEnv()...)
	}
	setter.SetExtraEnv(combined)
}
