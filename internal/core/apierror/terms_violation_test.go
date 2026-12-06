package apierror

import (
	"net/http"
	"strings"
	"testing"
)

const tosBody = `{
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

// TestTermsViolationMessagePutsTheSentenceAboveTheAppealLink is the
// 1.5.25 GEMINI_API_KEY fix: the user sees the server's sentence, then the
// appeal link — not the payload the sentence arrived in.
func TestTermsViolationMessagePutsTheSentenceAboveTheAppealLink(t *testing.T) {
	err := &HTTPError{StatusCode: http.StatusForbidden, Body: []byte(tosBody)}
	got := TermsViolationMessage(err)
	want := "This service has been disabled in this account for violation of Terms of Service. " +
		"Please submit an appeal to continue using this product.\n" +
		"Submit Appeal: https://forms.gle/hGzM9MEUv2azZsrb9"
	if got != want {
		t.Fatalf("TermsViolationMessage() = %q, want %q", got, want)
	}
	if strings.Contains(got, `"details"`) || strings.Contains(got, `"@type"`) {
		t.Fatalf("the raw payload leaked into the notice: %q", got)
	}
}

// TestTermsViolationMessageFallsBackToTheURLInTheBody pins the loose
// shape: a body that only mentions an appeal URL still gets it, on its own
// line.
func TestTermsViolationMessageFallsBackToTheURLInTheBody(t *testing.T) {
	body := `{"error":{"code":403,"message":"Your account has been suspended.","status":"PERMISSION_DENIED"}}`
	// The URL lives outside the JSON: some intermediaries append a hint.
	err := &HTTPError{StatusCode: http.StatusForbidden, Body: []byte(body + "\nhttps://support.google.com/accounts/answer/appeal")}
	got := TermsViolationMessage(err)
	want := "Your account has been suspended.\nhttps://support.google.com/accounts/answer/appeal"
	if got != want {
		t.Fatalf("TermsViolationMessage() = %q, want %q", got, want)
	}
}

// TestTermsViolationMessageLeavesOtherFailuresAlone pins that the override
// is narrow: a plain 403 without a terms-of-service signal keeps the
// caller's own formatting.
func TestTermsViolationMessageLeavesOtherFailuresAlone(t *testing.T) {
	err := &HTTPError{StatusCode: http.StatusForbidden, Body: []byte(`{"error":{"message":"Permission denied for this model."}}`)}
	if got := TermsViolationMessage(err); got != "" {
		t.Fatalf("TermsViolationMessage() = %q, want empty", got)
	}
	if got := TermsViolationMessage(nil); got != "" {
		t.Fatalf("TermsViolationMessage(nil) = %q, want empty", got)
	}
}

// TestTermsViolationMessageWithoutALink keeps the sentence when the
// response carries no appeal URL at all.
func TestTermsViolationMessageWithoutALink(t *testing.T) {
	err := &HTTPError{StatusCode: http.StatusForbidden, Body: []byte(`{"error":{"message":"Account disabled for a terms of service violation."}}`)}
	got := TermsViolationMessage(err)
	if got != "Account disabled for a terms of service violation." {
		t.Fatalf("TermsViolationMessage() = %q", got)
	}
}
