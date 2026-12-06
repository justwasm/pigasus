package agentturn

import (
	"net/http"
	"testing"

	"github.com/justwasm/pigasus/agentlink"
	"github.com/justwasm/pigasus/internal/core/apierror"
)

// captureFrames collects the frames one emitError call produces.
func captureFrames() (*[]agentlink.Frame, func(agentlink.Frame) bool) {
	var frames []agentlink.Frame
	return &frames, func(f agentlink.Frame) bool {
		frames = append(frames, f)
		return true
	}
}

// TestEmitErrorTermsViolationUsesTheServerMessage is the 1.5.25
// GEMINI_API_KEY fix at the turn boundary: a 403 terms-of-service response
// reaches the transcript as the server's sentence plus the appeal link,
// not as a transport-prefixed payload.
func TestEmitErrorTermsViolationUsesTheServerMessage(t *testing.T) {
	body := `{
      "error": {
        "code": 403,
        "message": "This service has been disabled in this account for violation of Terms of Service. Please submit an appeal to continue using this product.",
        "status": "PERMISSION_DENIED",
        "details": [{
          "@type": "type.googleapis.com/google.rpc.ErrorInfo",
          "reason": "TOS_VIOLATION",
          "metadata": {
            "appeal_url": "https://forms.gle/hGzM9MEUv2azZsrb9",
            "appeal_url_link_text": "Submit Appeal"
          }
        }]
      }
    }`
	err := &apierror.HTTPError{StatusCode: http.StatusForbidden, Body: []byte(body)}

	frames, emit := captureFrames()
	emitError(err, emit)

	if len(*frames) != 1 || (*frames)[0].Notice == nil {
		t.Fatalf("emitError produced %d frames", len(*frames))
	}
	got := (*frames)[0].Notice.Text
	want := "This service has been disabled in this account for violation of Terms of Service. " +
		"Please submit an appeal to continue using this product.\n" +
		"Submit Appeal: https://forms.gle/hGzM9MEUv2azZsrb9"
	if got != want {
		t.Fatalf("notice = %q, want %q", got, want)
	}
}

// TestEmitErrorKeepsTheTransportPrefixForOtherFailures pins that the ToS
// branch does not swallow ordinary errors.
func TestEmitErrorKeepsTheTransportPrefixForOtherFailures(t *testing.T) {
	err := &apierror.HTTPError{StatusCode: http.StatusBadGateway, Body: []byte("bad gateway")}

	frames, emit := captureFrames()
	emitError(err, emit)

	if len(*frames) != 1 || (*frames)[0].Notice == nil {
		t.Fatalf("emitError produced %d frames", len(*frames))
	}
	if got := (*frames)[0].Notice.Text; got != err.Error() {
		t.Fatalf("notice = %q, want %q", got, err.Error())
	}
}
