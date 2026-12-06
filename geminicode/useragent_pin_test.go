package geminicode

import (
	"runtime"
	"strings"
	"testing"
)

// TestUserAgentIsTheMeasuredOne pins the header against the capture it came
// from. The `cl=` build number moves with every release, so this test failing
// is the reminder to re-read it from a fresh capture rather than to loosen the
// assertion.
//
// 【一手】 2026-12-06, agy 1.5.25 pointed at a local header logger through
// CLOUD_CODE_URL:
//
//	antigravity/cli/1.5.25 (aidev_client; os_type=darwin; arch=arm64; cl=1036773067; auth_method=consumer)
func TestUserAgentIsTheMeasuredOne(t *testing.T) {
	want := "antigravity/cli/1.5.25 (aidev_client; os_type=" + runtime.GOOS +
		"; arch=" + runtime.GOARCH + "; cl=1036773067; auth_method=consumer)"
	if got := UserAgent(); got != want {
		t.Fatalf("UserAgent() = %q\nwant %q\n\n"+
			"The reference's header moved. Re-capture it (point agy at a local header\n"+
			"logger via CLOUD_CODE_URL) and update both this test and userAgentTemplate.", got, want)
	}
}

// TestUserAgentNamesNoStaleVersion keeps the old pins from coming back.
func TestUserAgentNamesNoStaleVersion(t *testing.T) {
	got := UserAgent()
	for _, stale := range []string{"cli/1.5.3 ", "cli/1.4.4 ", "cli/1.4.7 ", "cli/1.3.5 ", "openagy-recovered"} {
		if strings.Contains(got, stale) {
			t.Errorf("UserAgent() still carries %q: %q", stale, got)
		}
	}
}
