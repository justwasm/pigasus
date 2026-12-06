package codec_test

import (
	"testing"

	"github.com/justwasm/pigasus/internal/infra/agyproxy/codec"
)

func TestNormalizeModelName(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", "gemini-4-hydrogen-high"},
		{"gemini-3.8-flash-high", "gemini-3.8-flash-high"},
		{"gemini-3.8-flash-low", "gemini-3.8-flash-low"},
		{"gemini-4-hydrogen", "gemini-4-hydrogen-high"},
		{"gemini-4-hydrogen-low", "gemini-4-hydrogen-low"},
		{"gemini-4-hydrogen-medium", "gemini-4-hydrogen-medium"},
		{"gemini-4-hydrogen-high", "gemini-4-hydrogen-high"},
		{"gemini-4-hydrogen-xhigh", "gemini-4-hydrogen-xhigh"},
		{"gemini-4-hydrogen-sonar", "gemini-4-hydrogen-sonar"},
		{"gemini-4-hydrogen-sonar-low", "gemini-4-hydrogen-sonar-low"},
		{"gemini-4-hydrogen-sonar-medium", "gemini-4-hydrogen-sonar-medium"},
		{"gemini-4-hydrogen-sonar-high", "gemini-4-hydrogen-sonar-high"},
		{"gemini-4-hydrogen-sonar-xhigh", "gemini-4-hydrogen-sonar-xhigh"},
		{"Gemini 4 Hydrogen (Sonar) (Low)", "gemini-4-hydrogen-sonar-low"},
		{"google/gemini-4-hydrogen-xhigh", "gemini-4-hydrogen-xhigh"},
		{"models/gemini-4-hydrogen-sonar-high", "gemini-4-hydrogen-sonar-high"},
		{"flash-medium", "gemini-4-hydrogen-medium"},
		{"flash-low", "gemini-4-hydrogen-low"},
		{"gemini", "gemini-4-hydrogen-high"},
		{"gemini-3.8-flash", "gemini-3.8-flash-high"},
		{"gemini-3.8-flash-medium", "gemini-3.8-flash-medium"},
		{"gemini-3.1-pro-high", "gemini-3.1-pro-high"},
		{"gemini-3.1-pro-low", "gemini-3.1-pro-low"},
		{"gemini-2.5-pro", "gemini-2.5-pro"},
		{"gemini-2.5-flash", "gemini-2.5-flash"},
		{"gpt-6.1-sol", "gemini-4-hydrogen-high"},
		{"gpt-6-astra", "gemini-4-hydrogen-high"},
		{"gpt-5.6-luna", "gemini-4-hydrogen-high"},
		{"gpt-5.6-terra", "gemini-4-hydrogen-high"},
		{"gpt-4o", "gemini-4-hydrogen-high"},
		{"sol", "gemini-4-hydrogen-high"},
		{"luna", "gemini-4-hydrogen-high"},
		{"o1-preview", "gemini-4-hydrogen-high"},
		{"o3-mini", "gemini-4-hydrogen-high"},
		{"o4-mini", "gemini-4-hydrogen-high"},
		{"gpt-oss-120b-medium", "gpt-oss-120b-medium"},
		{"claude-sonnet-4-6", "claude-sonnet-4-6"},
	}
	for _, tc := range cases {
		got := codec.NormalizeModelName(tc.in)
		if got != tc.want {
			t.Errorf("codec.NormalizeModelName(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
