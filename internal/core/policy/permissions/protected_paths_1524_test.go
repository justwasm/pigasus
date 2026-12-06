package permissions

import (
	"os"
	"path/filepath"
	"testing"

	corehooks "github.com/justwasm/pigasus/internal/core/policy/hooks"
)

// TestConfigHomeTargets_Anchoring distinguishes user configuration from project files.
func TestConfigHomeTargets_Anchoring(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	useProtectedPathsTestHome(t, home)

	for _, tc := range []struct {
		name      string
		path      string
		protected bool
	}{
		{"gemini-root", filepath.Join(home, ".gemini"), true},
		{"gemini-file", filepath.Join(home, ".gemini", "rules", "user.md"), true},
		{"openagy-root", filepath.Join(home, ".openagy"), true},
		{"openagy-file", filepath.Join(home, ".openagy", "accounts.json"), true},
		{"mixed-case", filepath.Join(home, ".GeMiNi", "rules", "user.md"), true},
		{"project-gemini", filepath.Join(home, "project", ".gemini", "rules", "project.md"), false},
		{"project-openagy", filepath.Join(home, "project", ".openagy", "project.json"), false},
		{"home-prefix-neighbour", filepath.Join(home+"-other", ".gemini", "rules", "user.md"), false},
		{"config-prefix-neighbour", filepath.Join(home, ".gemini-backup", "rules", "user.md"), false},
		{"other-home", filepath.Join(filepath.Dir(home), "other", ".gemini", "rules", "user.md"), false},
		{"relative", filepath.Join(".gemini", "rules", "project.md"), false},
		{"empty", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertTargetProtection(t, tc.path, tc.protected, tc.protected)
		})
	}
}

// TestProtectedTargets_AcrossModes1524 pins the read/write asymmetry in both scopes.
func TestProtectedTargets_AcrossModes1524(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	useProtectedPathsTestHome(t, home)
	project := filepath.Join(home, "project")

	targets := []struct {
		name       string
		path       string
		wantRead   Verdict
		wantWrite  Verdict
		projectOwn bool
	}{
		{"home-gemini", filepath.Join(home, ".gemini", "rules", "user.md"), Deny, Ask, false},
		{"home-openagy", filepath.Join(home, ".openagy", "accounts.json"), Deny, Ask, false},
		{"vscode-root", filepath.Join(project, ".vscode"), Allow, Ask, false},
		{"vscode-tasks", filepath.Join(project, ".vscode", "tasks.json"), Allow, Ask, false},
		{"vscode-launch", filepath.Join(project, ".vscode", "launch.json"), Allow, Ask, false},
		{"vscode-extensions", filepath.Join(project, ".vscode", "extensions.json"), Allow, Ask, false},
		{"vscode-arbitrary", filepath.Join(project, ".vscode", "nested", "ordinary.txt"), Allow, Ask, false},
		{"env-readable", filepath.Join(project, ".env"), Allow, Ask, false},
		{"project-gemini", filepath.Join(project, ".gemini", "rules", "project.md"), Allow, Allow, true},
		{"project-openagy", filepath.Join(project, ".openagy", "project.json"), Allow, Allow, true},
	}

	for _, mode := range []struct {
		name             string
		mode             AgentMode
		wantProjectWrite Verdict
	}{
		{"default", ModeDefault, Ask},
		{"accept-edits", ModeAcceptEdits, Allow},
		{"auto", ModeAuto, Allow},
		{"plan", ModePlan, Ask},
	} {
		for _, scope := range []struct {
			name string
			root string
		}{
			{"inside-workspace", home},
			{"outside-workspace", filepath.Join(home, "other-project")},
		} {
			pol := Policy{
				Mode:           mode.mode,
				ToolPermission: ToolPermissionRequestReview,
				WorkspaceRoots: []string{scope.root},
			}
			for _, target := range targets {
				if target.projectOwn && scope.name == "outside-workspace" {
					// Ordinary hidden files outside the workspace still use the
					// existing outside-workspace policy, not the home boundary.
					continue
				}
				t.Run(mode.name+"/"+scope.name+"/"+target.name, func(t *testing.T) {
					wantWrite := target.wantWrite
					if target.projectOwn {
						wantWrite = mode.wantProjectWrite
					}
					for _, call := range []struct {
						tool string
						want Verdict
					}{
						{"read_file", target.wantRead},
						{"write_file", wantWrite},
						{"write_to_file", wantWrite},
						{"edit_file", wantWrite},
					} {
						if got := pol.DecideCall(target.path, nil, call.tool); got != call.want {
							t.Errorf("%s(%q) = %v, want %v", call.tool, target.path, got, call.want)
						}
					}
				})
			}
		}
	}
}

// TestConfigHomeTargets_SymlinkAliases covers both HOME spellings and missing suffixes.
func TestConfigHomeTargets_SymlinkAliases(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "physical", "home")
	useProtectedPathsTestHome(t, home)
	homeAlias := filepath.Join(root, "home-alias")
	if err := os.Symlink(home, homeAlias); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	for _, config := range []string{".gemini", ".openagy"} {
		configDir := filepath.Join(home, config)
		if err := os.MkdirAll(configDir, 0o755); err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(configDir, "state.txt")
		if err := os.WriteFile(file, []byte("synthetic\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		fileAlias := filepath.Join(root, config+"-file-alias")
		if err := os.Symlink(file, fileAlias); err != nil {
			t.Fatal(err)
		}
		dirAlias := filepath.Join(root, config+"-directory-alias")
		if err := os.Symlink(configDir, dirAlias); err != nil {
			t.Fatal(err)
		}
		redirect := filepath.Join(configDir, "redirect")
		if err := os.Symlink(root, redirect); err != nil {
			t.Fatal(err)
		}

		for _, homePath := range []string{home, homeAlias} {
			t.Run(config+"/"+filepath.Base(homePath), func(t *testing.T) {
				useProtectedPathsTestHome(t, homePath)
				for _, target := range []string{
					file,
					filepath.Join(homeAlias, config, "state.txt"),
					filepath.Join(home, config, "new", "missing.txt"),
					filepath.Join(homeAlias, config, "new", "missing.txt"),
					fileAlias,
					filepath.Join(dirAlias, "new", "missing.txt"),
					filepath.Join(redirect, "ordinary.txt"),
				} {
					assertTargetProtection(t, target, true, true)
					pol := Policy{Mode: ModeAuto, WorkspaceRoots: []string{root}}
					for _, call := range []struct {
						tool string
						want Verdict
					}{{"read_file", Deny}, {"write_file", Ask}} {
						if got := pol.DecideCall(target, nil, call.tool); got != call.want {
							t.Errorf("%s(%q) = %v, want %v", call.tool, target, got, call.want)
						}
					}
				}
				assertTargetProtection(t, filepath.Join(homePath, "project", config, "rules.md"), false, false)
			})
		}
	}
}

// TestProtectedTargets_Precedence1524 preserves explicit decisions and force_ask.
func TestProtectedTargets_Precedence1524(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	useProtectedPathsTestHome(t, home)
	for _, request := range []struct {
		name   string
		target string
		tool   string
	}{
		{"home-read", filepath.Join(home, ".gemini", "rules", "user.md"), "read_file"},
		{"home-write", filepath.Join(home, ".openagy", "accounts.json"), "write_file"},
		{"vscode-write", filepath.Join(home, "project", ".vscode", "tasks.json"), "edit_file"},
	} {
		t.Run(request.name, func(t *testing.T) {
			rules := []Rule{{Action: ToolAction(request.tool), Pattern: request.target}}
			for _, tc := range []struct {
				name   string
				policy Policy
				want   Verdict
			}{
				{"skip-permissions", Policy{SkipPermissions: true}, Allow},
				{"always-proceed", Policy{ToolPermission: ToolPermissionAlwaysProceed}, Allow},
				{"explicit-allow", Policy{Allow: rules}, Allow},
				{"explicit-ask-over-allow", Policy{Ask: rules, Allow: rules}, Ask},
				{"explicit-deny-over-ask-allow", Policy{Deny: rules, Ask: rules, Allow: rules}, Deny},
				{"strict-policy", Policy{Strict: true}, Ask},
				{"strict-setting", Policy{ToolPermission: ToolPermissionStrict}, Ask},
			} {
				t.Run(tc.name, func(t *testing.T) {
					pol := tc.policy
					pol.Mode = ModeAuto
					if got := pol.DecideCall(request.target, nil, request.tool); got != tc.want {
						t.Errorf("verdict = %v, want %v", got, tc.want)
					}
				})
			}
			pol := Policy{Mode: ModeAuto, Allow: rules}
			if !pol.HasGrant(request.target, request.tool) {
				t.Fatal("explicit allow must provide a cached grant")
			}
			if got := pol.HookVerdict(corehooks.DecisionForceAsk, request.target, request.tool); got != ForceAsk {
				t.Errorf("force_ask with a cached grant = %v, want ForceAsk", got)
			}
		})
	}
}

// useProtectedPathsTestHome confines home-dependent checks to a synthetic directory.
func useProtectedPathsTestHome(t *testing.T, home string) {
	t.Helper()
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
}

// assertTargetProtection checks the shared path predicates with separate read/write expectations.
func assertTargetProtection(t *testing.T, target string, wantRead, wantWrite bool) {
	t.Helper()
	for _, check := range []struct {
		name string
		fn   func(string) bool
		want bool
	}{
		{"read", isProtectedReadTarget, wantRead},
		{"write", isProtectedWriteTarget, wantWrite},
	} {
		if got := check.fn(target); got != check.want {
			t.Errorf("%s protection for %q = %v, want %v", check.name, target, got, check.want)
		}
	}
}
