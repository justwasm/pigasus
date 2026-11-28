package agy

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// baselineBinary returns the reference binary the tracked baseline was
// extracted from, so the script compares the baseline against ITSELF.
//
// Without this the analyzer picks `~/.openagy/bin/agy` — a symlink that on a
// long-lived machine still points at an older release — and the run reports
// that release's drift against the newer baseline. That is a real drift
// report, but it is not what these two tests assert: they assert that the
// tracked baseline is internally clean.
func baselineBinary(t *testing.T) string {
	t.Helper()
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skipf("no home directory: %v", err)
	}
	p := filepath.Join(home, ".local", "bin", "agy")
	if _, err := os.Stat(p); err != nil {
		t.Skipf("no installed reference binary at %s: %v", p, err)
	}
	return p
}

// pinnedReferenceVersion is the version the tracked baseline was extracted
// from, read from the drift lock.
func pinnedReferenceVersion() (string, error) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "internal", "infra", "referencedrift", "reference.lock.json"))
	if err != nil {
		return "", err
	}
	var lock struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(raw, &lock); err != nil {
		return "", err
	}
	return lock.Version, nil
}

func findRepoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("failed to get wd: %v", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatalf("could not locate repo root containing go.mod from %s", dir)
		}
		dir = parent
	}
}

func TestDriftCheckScript_CleanRun(t *testing.T) {
	root := findRepoRoot(t)
	scriptPath := filepath.Join(root, "scripts", "re", "drift_check.sh")

	cmd := exec.Command("bash", scriptPath, "--binary", baselineBinary(t), "--no-update-docs")
	cmd.Dir = root
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("drift_check.sh execution failed: %v\nOutput:\n%s", err, string(out))
	}

	outStr := string(out)
	if !strings.Contains(outStr, "[CLEAN]") {
		t.Errorf("expected [CLEAN] in baseline run, got output:\n%s", outStr)
	}
	if !strings.Contains(outStr, "All upstream reference contracts are fully aligned") {
		t.Errorf("expected clean alignment confirmation, got:\n%s", outStr)
	}
}

func TestDriftCheckScript_SimulateCanaryAlerts(t *testing.T) {
	root := findRepoRoot(t)
	scriptPath := filepath.Join(root, "scripts", "re", "drift_check.sh")

	cmd := exec.Command("bash", scriptPath, "--simulate-canary", "--fail-on-drift", "--no-update-docs")
	cmd.Dir = root
	out, err := cmd.CombinedOutput()
	// Must fail with non-zero exit code due to --fail-on-drift
	if err == nil {
		t.Fatalf("expected non-zero exit code with --fail-on-drift on simulated canary, got success.\nOutput:\n%s", string(out))
	}

	outStr := string(out)
	if !strings.Contains(outStr, "[CRITICAL]") {
		t.Errorf("expected [CRITICAL] badge in output, got:\n%s", outStr)
	}

	// Verify specific alerts were surfaced
	expectedItems := []string{
		"batch_execute",
		"edit_file.Checksum",
		"run_command.TimeoutSeconds",
		"/canary-tune",
		"/parallel-run",
		"--canary-feature-gate",
		"CanaryAgentService",
	}

	for _, item := range expectedItems {
		if !strings.Contains(outStr, item) {
			t.Errorf("expected alert for item %q in output, but was missing:\n%s", item, outStr)
		}
	}
}

func TestDriftCheckScript_JSONReport(t *testing.T) {
	root := findRepoRoot(t)
	scriptPath := filepath.Join(root, "scripts", "re", "drift_check.sh")

	tmpDir := t.TempDir()
	jsonReportPath := filepath.Join(tmpDir, "report.json")
	mdReportPath := filepath.Join(tmpDir, "report.md")

	cmd := exec.Command(
		"bash", scriptPath,
		"--binary", baselineBinary(t),
		"--report-json", jsonReportPath,
		"--report-md", mdReportPath,
		"--no-update-docs",
	)
	cmd.Dir = root
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("drift_check.sh JSON run failed: %v\nOutput:\n%s", err, string(out))
	}

	// Verify JSON report
	rawJSON, err := os.ReadFile(jsonReportPath)
	if err != nil {
		t.Fatalf("failed to read generated JSON report: %v", err)
	}

	var report map[string]interface{}
	if err := json.Unmarshal(rawJSON, &report); err != nil {
		t.Fatalf("failed to parse JSON report: %v\nRaw: %s", err, string(rawJSON))
	}

	// The expected version follows the tracked lock rather than a literal,
	// so a pin bump does not need a second edit here — and a run that
	// compared against some OTHER baseline still fails, because the
	// analyzer's default baseline is the pinned extraction.
	wantVersion, err := pinnedReferenceVersion()
	if err != nil {
		t.Fatalf("read the reference pin: %v", err)
	}
	if report["baseline_version"] != wantVersion {
		t.Errorf("expected baseline_version %s, got %v", wantVersion, report["baseline_version"])
	}
	// The baseline and the candidate are the same release, so a clean result is
	// the correct outcome and this assertion has teeth: it fails if the drift
	// analyzer ever starts inventing differences between a tree and itself, or
	// if the resolved candidate binary is not the one the baseline was extracted
	// from. That second case is real - the analyzer prefers ~/.openagy/bin/agy,
	// so a stale cache entry there makes this run report the delta between two
	// different releases and this test is what notices.
	if report["overall_status"] != "CLEAN" {
		t.Errorf("expected overall_status CLEAN for a same-release baseline, got %v (%d alerts)",
			report["overall_status"], len(report["alerts"].([]interface{})))
	}
	if alerts, ok := report["alerts"].([]interface{}); !ok {
		t.Errorf("expected an alerts array in the report, got %T", report["alerts"])
	} else if len(alerts) != 0 {
		t.Errorf("expected no alerts for a same-release baseline, got %d: %v", len(alerts), alerts)
	}

	// Verify Markdown report
	rawMD, err := os.ReadFile(mdReportPath)
	if err != nil {
		t.Fatalf("failed to read generated Markdown report: %v", err)
	}
	if !strings.Contains(string(rawMD), "Automated Reference Drift Inspection & Parity Audit") {
		t.Errorf("expected Markdown report header missing: %s", string(rawMD))
	}
}
