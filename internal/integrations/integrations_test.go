package integrations

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestInstallLifecycle(t *testing.T) {
	home := t.TempDir()
	tg, _ := Find("omp")
	if s := tg.Status(home, "/opt/agm"); s != "not installed" {
		t.Fatalf("status %q", s)
	}
	if err := tg.Install(home, "/opt/agm"); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(home, tg.Path))
	body := string(data)
	if !strings.Contains(body, `"omp"`) || !strings.Contains(body, `"/opt/agm"`) || strings.Contains(body, "__MESH_") {
		t.Fatal("placeholders not rendered")
	}
	if s := tg.Status(home, "/opt/agm"); s != "current" {
		t.Fatalf("status %q, want current", s)
	}
	if s := tg.Status(home, "/moved/agm"); s != "outdated" {
		t.Fatalf("status %q, want outdated after binary moved", s)
	}
	if err := tg.Uninstall(home); err != nil || tg.Status(home, "/opt/agm") != "not installed" {
		t.Fatalf("uninstall: %v", err)
	}

	// A user file at our path is never overwritten or removed.
	os.WriteFile(filepath.Join(home, tg.Path), []byte("mine"), 0o644)
	if tg.Install(home, "/opt/agm") == nil || tg.Uninstall(home) == nil {
		t.Fatal("foreign file must be left alone")
	}
}

func TestClaudeInstallsPermissionRequestPresenceHook(t *testing.T) {
	home := t.TempDir()
	tg, _ := Find("claude")
	if err := tg.Install(home, "/opt/agm"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(home, ".claude/settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"PermissionRequest"`) {
		t.Fatalf("Claude PermissionRequest hook was not installed:\n%s", data)
	}
	if err := tg.Uninstall(home); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(home, ".claude/settings.json")); err != nil || strings.Contains(string(data), "PermissionRequest") {
		t.Fatalf("Claude PermissionRequest hook was not removed: %v\n%s", err, data)
	}
}

func TestOpencodeListEntry(t *testing.T) {
	home := t.TempDir()
	cfg := filepath.Join(home, ".config/opencode/cli.json")
	os.MkdirAll(filepath.Dir(cfg), 0o755)
	os.WriteFile(cfg, []byte(`{"plugins":["./herdr-opencode"],"theme":"x"}`), 0o644)
	tg, _ := Find("opencode")
	for range 2 { // idempotent
		if err := tg.Install(home, "/opt/agm"); err != nil {
			t.Fatal(err)
		}
	}
	data, _ := os.ReadFile(cfg)
	if got := string(data); strings.Count(got, "./agent-mesh") != 1 || !strings.Contains(got, "./herdr-opencode") || !strings.Contains(got, `"theme": "x"`) {
		t.Fatalf("cli.json after install: %s", got)
	}
	if err := tg.Uninstall(home); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(cfg)
	if got := string(data); strings.Contains(got, "agent-mesh") || !strings.Contains(got, "./herdr-opencode") {
		t.Fatalf("cli.json after uninstall: %s", got)
	}
}

// TestOpencodeSymlinkedSharedConfigRefused: install and uninstall through a
// symlinked shared config refuse before any backup or write, leaving the
// link and its target untouched; an already-current link stays a no-op.
func TestOpencodeSymlinkedSharedConfigRefused(t *testing.T) {
	home := t.TempDir()
	tg, _ := Find("opencode")
	cfg := filepath.Join(home, ".config/opencode/cli.json")
	if err := os.MkdirAll(filepath.Dir(cfg), 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "cli-target.json")
	orig := "{\"plugins\":[\"./herdr-opencode\"],\"theme\":\"x\"}"
	if err := os.WriteFile(target, []byte(orig), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, cfg); err != nil {
		t.Fatal(err)
	}
	intact := func() {
		t.Helper()
		info, err := os.Lstat(cfg)
		if err != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("shared config no longer a symlink: %v", err)
		}
		if data, err := os.ReadFile(target); string(data) != orig || err != nil {
			t.Fatalf("link target changed: %q %v", data, err)
		}
		if _, err := os.Lstat(cfg + ".bak"); !os.IsNotExist(err) {
			t.Fatal("backup written for a refused symlink")
		}
	}

	if err := tg.Install(home, "/opt/agm"); err == nil || !strings.Contains(err.Error(), "symbolic link") {
		t.Fatalf("install through symlink: %v", err)
	}
	intact()
	if _, err := os.Lstat(filepath.Join(home, tg.Path)); !os.IsNotExist(err) {
		t.Fatal("adapter written before the symlink refusal")
	}

	// Uninstall, with mesh entries in the target, must refuse the same way.
	if err := os.Remove(cfg); err != nil {
		t.Fatal(err)
	}
	// State the uninstall path must refuse on: an installed config, now symlinked.
	plain := filepath.Join(t.TempDir(), "cli.json")
	if err := os.WriteFile(cfg, []byte(orig), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := tg.Install(home, "/opt/agm"); err != nil {
		t.Fatal(err)
	}
	os.Remove(cfg + ".bak") // the refused uninstall below must not recreate it
	data, err := os.ReadFile(cfg)
	if err != nil {
		t.Fatal(err)
	}
	installed := string(data)
	adapter, err := os.ReadFile(filepath.Join(home, tg.Path))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(cfg); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(plain, cfg); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(plain, []byte(installed), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := tg.Uninstall(home); err == nil || !strings.Contains(err.Error(), "symbolic link") {
		t.Fatalf("uninstall through symlink: %v", err)
	}
	if now, err := os.ReadFile(filepath.Join(home, tg.Path)); err != nil || string(now) != string(adapter) {
		t.Fatalf("adapter removed before the symlink refusal: %q %v", now, err)
	}
	info, err := os.Lstat(cfg)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("shared config no longer a symlink: %v", err)
	}
	if data, err := os.ReadFile(plain); string(data) != installed || err != nil {
		t.Fatalf("link target changed by uninstall: %q %v", data, err)
	}
	if _, err := os.Lstat(cfg + ".bak"); !os.IsNotExist(err) {
		t.Fatal("backup written for a refused uninstall")
	}
}

// TestAgySymlinkedSecondEditPreflightsFirst: with only the second of two
// shared configs symlinked, install refuses before applying the first edit.
func TestAgySymlinkedSecondEditPreflightsFirst(t *testing.T) {
	home := t.TempDir()
	tg, _ := Find("agy")
	second := filepath.Join(home, ".gemini/antigravity-cli/settings.json")
	if err := os.MkdirAll(filepath.Dir(second), 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "agy-settings.json")
	if err := os.WriteFile(target, []byte("{\"permissions\":{\"allow\":[]}}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, second); err != nil {
		t.Fatal(err)
	}
	if err := tg.Install(home, "/opt/agm"); err == nil || !strings.Contains(err.Error(), "symbolic link") {
		t.Fatalf("install through symlink: %v", err)
	}
	first := filepath.Join(home, ".gemini/config/hooks.json")
	if _, err := os.Lstat(first); !os.IsNotExist(err) {
		t.Fatal("first edit applied before the symlink refusal")
	}
	info, err := os.Lstat(second)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("second config no longer a symlink: %v", err)
	}
}

// TestAgyMalformedSecondEditPrevalidatesInstall: a bad later shared config
// fails the whole install before any earlier edit is written.
func TestAgyMalformedSecondEditPrevalidatesInstall(t *testing.T) {
	home := t.TempDir()
	tg, _ := Find("agy")
	first := filepath.Join(home, ".gemini/config/hooks.json")
	second := filepath.Join(home, ".gemini/antigravity-cli/settings.json")
	for _, p := range []string{first, second} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(first, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(second, []byte("{bad}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := tg.Install(home, "/opt/agm"); err == nil {
		t.Fatal("install with malformed second config succeeded")
	}
	if data, err := os.ReadFile(first); err != nil || string(data) != "{}" {
		t.Fatalf("first edit applied before malformed refusal: %q %v", data, err)
	}
}

// TestFactoryLifecycle: install/status/uninstall on a disposable HOME keeps
// user keys (including hooksDisabled) and foreign hooks in hooks.json intact,
// and a foreign ManagedDir.. sees only our entries.
func TestFactoryLifecycle(t *testing.T) {
	home := t.TempDir()
	tg, _ := Find("droid")
	cfg := filepath.Join(home, ".factory/hooks.json")
	if err := os.MkdirAll(filepath.Dir(cfg), 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(cfg, []byte("{\"hooksDisabled\":false,\"PreToolUse\":[{\"matcher\":\"Read\",\"hooks\":[{\"type\":\"command\",\"command\":\"mine\"}]}]}"), 0o644)
	if s := tg.Status(home, "/opt/agm"); s != "not installed" {
		t.Fatalf("status %q", s)
	}
	if err := tg.Install(home, "/opt/agm"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(cfg)
	if err != nil {
		t.Fatal(err)
	}
	body := string(data)
	for _, want := range []string{"\"hooksDisabled\": false", "\"command\": \"mine\"", "hook droid"} {
		if !strings.Contains(body, want) {
			t.Fatalf("hooks.json after install missing %q: %s", want, body)
		}
	}
	for _, ev := range []string{"SessionStart", "UserPromptSubmit", "SessionEnd"} {
		if !strings.Contains(body, "\""+ev+"\"") {
			t.Fatalf("hooks.json missing event %s: %s", ev, body)
		}
	}
	if strings.Count(body, "hook droid") != 5 {
		t.Fatalf("want 5 droid hooks, got: %s", body)
	}
	if s := tg.Status(home, "/opt/agm"); s != "current" {
		t.Fatalf("status %q, want current", s)
	}
	if err := tg.Install(home, "/opt/agm"); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(cfg)
	if strings.Count(string(data), "hook droid") != 5 {
		t.Fatalf("duplicate hooks after re-install: %s", data)
	}
	if err := tg.Uninstall(home); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(cfg)
	body = string(data)
	for _, gone := range []string{"SessionStart", "UserPromptSubmit", "SessionEnd"} {
		if strings.Contains(body, gone) || strings.Contains(body, "hook droid") {
			t.Fatalf("mesh entries left after uninstall: %s", body)
		}
	}
	for _, want := range []string{"\"hooksDisabled\": false", "\"command\": \"mine\"", "\"matcher\": \"Read\""} {
		if !strings.Contains(body, want) {
			t.Fatalf("user config damaged by uninstall, missing %q: %s", want, body)
		}
	}
	if s := tg.Status(home, "/opt/agm"); s != "not installed" {
		t.Fatalf("status after uninstall %q", s)
	}
}

func TestFactoryRefusesToShadowSettingsHooks(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".factory")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	settings := []byte(`{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"user-stop"}]}]}}`)
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), settings, 0o644); err != nil {
		t.Fatal(err)
	}
	tg, _ := Find("droid")
	err := tg.Install(home, "/opt/agm")
	if err == nil || !strings.Contains(err.Error(), "Stop") || !strings.Contains(err.Error(), "settings.json") {
		t.Fatalf("install shadowed user hooks without naming them: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "hooks.json")); !os.IsNotExist(err) {
		t.Fatalf("refused install wrote hooks.json: %v", err)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "settings.json")); string(data) != string(settings) {
		t.Fatalf("refused install changed settings.json: %s", data)
	}
	if err := os.WriteFile(filepath.Join(dir, "hooks.json"), []byte(`{"Stop":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := tg.Install(home, "/opt/agm"); err != nil {
		t.Fatalf("already shadowed settings hooks blocked install: %v", err)
	}
}

func TestInstallRefusesExecutablePathWithShellCharacters(t *testing.T) {
	home := t.TempDir()
	tg, _ := Find("claude")
	err := tg.Install(home, "/tmp/with space/agm")
	if err == nil || !strings.Contains(err.Error(), "shell metacharacter") {
		t.Fatalf("unsafe executable path was not refused: %v", err)
	}
	err = tg.Install(home, "/tmp/agm;rm")
	if err == nil || !strings.Contains(err.Error(), "shell metacharacter") {
		t.Fatalf("shell character was not refused: %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(home, ".claude/settings.json")); statErr == nil {
		t.Fatal("refused install wrote settings.json")
	}
}

// TestFactoryLeavesUnrelatedRootValuesAlone: unrelated root keys - including
// empty arrays, arrays of non-hook objects, null members and foreign events -
// are never rewritten by install or uninstall.
func TestFactoryLeavesUnrelatedRootValuesAlone(t *testing.T) {
	home := t.TempDir()
	tg, _ := Find("droid")
	cfg := filepath.Join(home, ".factory/hooks.json")
	if err := os.MkdirAll(filepath.Dir(cfg), 0o755); err != nil {
		t.Fatal(err)
	}
	orig := "{\"hooksDisabled\":true,\"EmptyStuff\":[],\"Other\":[{\"foo\":1},null],\"ForeignEvent\":[{\"matcher\":\"x\"}]}"
	if err := os.WriteFile(cfg, []byte(orig), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := tg.Install(home, "/opt/agm"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(cfg)
	if err != nil {
		t.Fatal(err)
	}
	body := string(data)
	for _, keep := range []string{"\"hooksDisabled\": true", "\"EmptyStuff\": []", "\"foo\": 1", "null", "\"matcher\": \"x\""} {
		if !strings.Contains(body, keep) {
			t.Fatalf("unrelated root value rewritten, missing %q: %s", keep, body)
		}
	}
	if strings.Count(body, "hook droid") != 5 {
		t.Fatalf("want 5 droid hooks: %s", body)
	}
	if err := tg.Uninstall(home); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(cfg)
	body = string(data)
	for _, keep := range []string{"\"hooksDisabled\": true", "\"EmptyStuff\": []", "\"matcher\": \"x\""} {
		if !strings.Contains(body, keep) {
			t.Fatalf("unrelated root value damaged by uninstall, missing %q: %s", keep, body)
		}
	}
	// Original non-hook values survive verbatim in the parsed doc: the
	// unrelated entries are still empty arrays / objects / null after we are gone.
	if strings.Contains(body, "SessionStart") || strings.Contains(body, "UserPromptSubmit") || strings.Contains(body, "SessionEnd") {
		t.Fatalf("managed events left after uninstall: %s", body)
	}
}

// TestFactoryRejectsBadManagedShape: a managed event key holding an unsupported
// shape rejects install/uninstall with an error and leaves the file untouched
// (no partial write, no backup).
func TestFactoryRejectsBadManagedShape(t *testing.T) {
	for _, bad := range []string{
		`{"SessionStart":{}}`,
		`{"SessionStart":[null]}`,
		`{"SessionStart":[42]}`,
		`{"SessionStart":null}`,
		`{"SessionStart":[{"hooks":"foreign"}]}`,
	} {
		home := t.TempDir()
		tg, _ := Find("droid")
		cfg := filepath.Join(home, ".factory/hooks.json")
		if err := os.MkdirAll(filepath.Dir(cfg), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(cfg, []byte(bad), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := tg.Install(home, "/opt/agm"); err == nil {
			t.Fatalf("install accepted bad config %s", bad)
		}
		if err := tg.Uninstall(home); err == nil {
			t.Fatalf("uninstall accepted bad config %s", bad)
		}
		data, err := os.ReadFile(cfg)
		if err != nil || string(data) != bad {
			t.Fatalf("rejected file changed: %q %v", data, err)
		}
		if _, err := os.Lstat(cfg + ".bak"); !os.IsNotExist(err) {
			t.Fatalf("backup written for rejected config %s", bad)
		}
	}
}

func TestClaudeHooksMerge(t *testing.T) {
	home := t.TempDir()
	cfg := filepath.Join(home, ".claude/settings.json")
	os.MkdirAll(filepath.Dir(cfg), 0o755)
	// Old installs added broad rules; the user owns Bash(agm restart *).
	orig := `{"hooks":{"SessionStart":[{"matcher":"x","hooks":[{"type":"command","command":"bash herdr.sh"}]}]},"theme":"auto","permissions":{"allow":["Bash(ls:*)","Bash(agm *)","Bash(/old/agm:*)","Bash(agm restart *)","Bash(agm watch)","Bash(agm resolve *)","Bash(/old/agm watch)"]}}`
	os.WriteFile(cfg, []byte(orig), 0o644)
	tg, _ := Find("claude")

	for range 2 { // idempotent
		if err := tg.Install(home, "/old/agm"); err != nil {
			t.Fatal(err)
		}
	}
	if s := tg.Status(home, "/old/agm"); s != "current" {
		t.Fatalf("status %q", s)
	}
	if s := tg.Status(home, "/new/agm"); s != "outdated" {
		t.Fatalf("status after move %q", s)
	}
	tg.Install(home, "/new/agm") // binary moved: old entries replaced, not duplicated
	data, _ := os.ReadFile(cfg)
	got := string(data)
	for _, want := range []string{"bash herdr.sh", "Bash(ls:*)", `"/new/agm hook claude --wait"`, `"asyncRewake": true`, "Bash(agm send *)", "Bash(/new/agm list)", "Bash(agm show *)", "Bash(agm whoami)", "Bash(agm inspect *)", "Bash(agm task *)", "Bash(agm wait *)", "Bash(agm ack *)", "Bash(agm restart *)"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %s in\n%s", want, got)
		}
	}
	if strings.Contains(got, "/old/agm") || strings.Contains(got, `"Bash(agm *)"`) || strings.Contains(got, "file") || strings.Count(got, "/new/agm hook claude\"") != 8 {
		t.Fatalf("stale or duplicate entries:\n%s", got)
	}
	// Rules earlier releases wrote for commands that are no longer pre-approved go too.
	for _, stale := range []string{`"Bash(agm watch)"`, `"Bash(agm resolve *)"`, `"Bash(/old/agm watch)"`} {
		if strings.Contains(got, stale) {
			t.Fatalf("stale rule %s kept:\n%s", stale, got)
		}
	}
	if strings.Index(got, `"hooks"`) > strings.Index(got, `"theme"`) || strings.Index(got, `"theme"`) > strings.Index(got, `"permissions"`) {
		t.Fatalf("top-level key order changed:\n%s", got)
	}

	if err := tg.Uninstall(home); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(cfg)
	got = string(data)
	if strings.Contains(got, "mesh") || strings.Contains(got, "agm send") || !strings.Contains(got, "bash herdr.sh") || !strings.Contains(got, "Bash(ls:*)") || !strings.Contains(got, "Bash(agm restart *)") {
		t.Fatalf("uninstall must leave only foreign entries:\n%s", got)
	}
	if s := tg.Status(home, "/new/agm"); s != "not installed" {
		t.Fatalf("status %q", s)
	}
}

// TestGrokHooksFile: Grok loads every ~/.grok/hooks/*.json. Ours holds four events
// (PreToolUse included; no waiter, no allow rules), other files and config.toml stay
// as they are, a user hook in our file outlives install and uninstall, and uninstall
// removes the file once it holds nothing of ours.
func TestSupportedBinaryNameAndOursAllow(t *testing.T) {
	for _, name := range []string{"agm", "agm.js", "agm-linux-x64", "agm-linux-arm64", "agm-darwin-x64", "agm-darwin-arm64"} {
		if !supportedBinaryName(name) {
			t.Fatalf("supportedBinaryName(%q) = false", name)
		}
		if !supportedBinaryName("/legacy/path/" + name) {
			t.Fatalf("supportedBinaryName with path for %q = false", name)
		}
	}
	for _, name := range []string{"agm.exe", "agm-x64", "agm-linux-386", "agm-linux-x64.bak", "agm-linux-x64x", "my-agm"} {
		if supportedBinaryName(name) {
			t.Fatalf("supportedBinaryName(%q) = true", name)
		}
	}
	for _, rule := range []string{"Bash(agm send *)", "Bash(agm.js send *)", "Bash(/old/agm-linux-x64 send *)", "Bash(/old/agm-darwin-arm64 send *)", "Bash(agm:*)", "Bash(/old/bin/agm.js list *)"} {
		if !oursAllow(rule) {
			t.Fatalf("oursAllow(%q) = false", rule)
		}
	}
	for _, rule := range []string{"Bash(my-agm send *)", "Bash(/old/agm-linux-386 send *)", "Bash(/old/agm-linux-x64x send *)", "Bash(agm restart *)", "Bash(notagm send *)"} {
		if oursAllow(rule) {
			t.Fatalf("oursAllow(%q) = true", rule)
		}
	}
}

func TestHookEditHandlesNullHooks(t *testing.T) {
	for _, tc := range []struct {
		name string
		tg   string
		file string
		raw  string
		keep []string
	}{
		{"claude", "claude", ".claude/settings.json", `{"hooks":null,"theme":"x","permissions":{"allow":["Bash(ls:*)"]}}`, []string{`"theme": "x"`, `"Bash(ls:*)"`}},
		{"codex", "codex", ".codex/hooks.json", `{"hooks":null,"theme":"x"}`, []string{`"theme": "x"`}},
		{"muse", "muse", ".config/muse/settings.json", `{"schema_version":1,"hooks":null,"theme":"x"}`, []string{`"theme": "x"`, `"schema_version": 1`}},
	} {
		tg, _ := Find(tc.tg)
		home := t.TempDir()
		cfg := filepath.Join(home, tc.file)
		os.MkdirAll(filepath.Dir(cfg), 0o755)
		os.WriteFile(cfg, []byte(tc.raw), 0o644)
		if err := tg.Install(home, "/opt/agm"); err != nil {
			t.Fatalf("%s hooks=null install: %v", tc.name, err)
		}
		data, _ := os.ReadFile(cfg)
		body := string(data)
		if !strings.Contains(body, "hook "+tc.tg) {
			t.Fatalf("%s hooks=null install missing hook: %s", tc.name, body)
		}
		for _, want := range tc.keep {
			if !strings.Contains(body, want) {
				t.Fatalf("%s hooks=null install lost unrelated %q: %s", tc.name, want, body)
			}
		}
		if s := tg.Status(home, "/opt/agm"); s != "current" {
			t.Fatalf("%s hooks=null status %q", tc.name, s)
		}
		if err := tg.Uninstall(home); err != nil {
			t.Fatalf("%s hooks=null uninstall: %v", tc.name, err)
		}
		data, _ = os.ReadFile(cfg)
		body = string(data)
		if strings.Contains(body, "hook "+tc.tg) {
			t.Fatalf("%s hooks=null uninstall left hooks: %s", tc.name, body)
		}
		for _, want := range tc.keep {
			if !strings.Contains(body, want) {
				t.Fatalf("%s hooks=null uninstall lost unrelated %q: %s", tc.name, want, body)
			}
		}
	}
}

func TestGrokLeavesPermissionsAlone(t *testing.T) {
	tg, _ := Find("grok")
	e := tg.Edits[0]
	const rule = "Bash(agm list *)"
	doc := []byte(`{"permissions":{"allow":["Bash(agm list *)"]}}`)
	for _, install := range []bool{true, false} {
		next, _, err := e.edit(doc, "/opt/agm", install)
		if err != nil || !strings.Contains(string(next), rule) {
			t.Fatalf("install=%v: permission lost: %s (%v)", install, next, err)
		}
		doc = next
	}
}

func TestGrokLegacyBinaryHooks(t *testing.T) {
	for _, legacy := range []string{"agm", "agm.js", "agm-linux-x64", "agm-linux-arm64", "agm-darwin-x64", "agm-darwin-arm64"} {
		home := t.TempDir()
		cfg := filepath.Join(home, ".grok", "hooks", "agent-mesh.json")
		if err := os.MkdirAll(filepath.Dir(cfg), 0o755); err != nil {
			t.Fatal(err)
		}
		cmd := "/legacy/path/" + legacy + " hook grok"
		content := `{"hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"` + cmd + `"}]}],"UserPromptSubmit":[{"hooks":[{"type":"command","command":"` + cmd + `"}]}],"SessionEnd":[{"hooks":[{"type":"command","command":"` + cmd + `"}]}]}}`
		if err := os.WriteFile(cfg, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		tg, _ := Find("grok")
		if s := tg.Status(home, "/opt/agm"); s != "outdated" {
			t.Fatalf("legacy %q: status %q, want outdated", legacy, s)
		}
		for range 2 {
			if err := tg.Install(home, "/opt/agm"); err != nil {
				t.Fatalf("legacy %q install: %v", legacy, err)
			}
		}
		data, _ := os.ReadFile(cfg)
		body := string(data)
		if strings.Count(body, "/opt/agm hook grok") != 4 {
			t.Fatalf("legacy %q: want 4 current hooks, got: %s", legacy, body)
		}
		if strings.Contains(body, "/legacy/path/"+legacy+" hook grok") {
			t.Fatalf("legacy %q: old entry duplicated: %s", legacy, body)
		}
		if s := tg.Status(home, "/opt/agm"); s != "current" {
			t.Fatalf("legacy %q: status after install %q", legacy, s)
		}
		if err := tg.Uninstall(home); err != nil {
			t.Fatalf("legacy %q uninstall: %v", legacy, err)
		}
		if _, err := os.Lstat(cfg); !os.IsNotExist(err) {
			t.Fatalf("legacy %q: file not removed by uninstall", legacy)
		}
		if s := tg.Status(home, "/opt/agm"); s != "not installed" {
			t.Fatalf("legacy %q: status after uninstall %q", legacy, s)
		}
	}
}

func TestGrokForeignBinaryHookUntouched(t *testing.T) {
	home := t.TempDir()
	cfg := filepath.Join(home, ".grok", "hooks", "agent-mesh.json")
	if err := os.MkdirAll(filepath.Dir(cfg), 0o755); err != nil {
		t.Fatal(err)
	}
	content := `{"hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"/foreign/my-agm hook grok"}]}]}}`
	if err := os.WriteFile(cfg, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	tg, _ := Find("grok")
	if s := tg.Status(home, "/opt/agm"); s != "not installed" {
		t.Fatalf("foreign binary status %q, want not installed", s)
	}
	if err := tg.Install(home, "/opt/agm"); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(cfg)
	body := string(data)
	if strings.Count(body, "/opt/agm hook grok") != 4 || !strings.Contains(body, "/foreign/my-agm hook grok") {
		t.Fatalf("foreign entry duplicated or removed: %s", body)
	}
	if err := tg.Uninstall(home); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(cfg)
	body = string(data)
	if !strings.Contains(body, "/foreign/my-agm hook grok") || strings.Contains(body, "/opt/agm hook grok") {
		t.Fatalf("uninstall foreign result: %s", body)
	}
}

func TestGrokHooksFile(t *testing.T) {
	home := t.TempDir()
	hooks := filepath.Join(home, ".grok", "hooks")
	file := filepath.Join(hooks, "agent-mesh.json")
	ok := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	write := func(p, content string) {
		ok(os.MkdirAll(filepath.Dir(p), 0o755))
		ok(os.WriteFile(p, []byte(content), 0o644))
	}
	read := func(p string) string {
		data, err := os.ReadFile(p)
		ok(err)
		return string(data)
	}
	const userHooks = `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"fmt.sh"}]}]}}`
	const toml = "model = \"grok-4\"\n"
	write(filepath.Join(hooks, "fmt.json"), userHooks)
	write(filepath.Join(home, ".grok", "config.toml"), toml)
	write(file, userHooks) // a user may keep hooks in a file of this name too
	tg, _ := Find("grok")
	untouched := func() {
		t.Helper()
		if read(filepath.Join(hooks, "fmt.json")) != userHooks || read(filepath.Join(home, ".grok", "config.toml")) != toml {
			t.Error("a file that is not ours changed")
		}
	}

	ok(tg.Install(home, "/opt/agm"))
	got := read(file)
	if n := strings.Count(got, "/opt/agm hook grok"); n != 4 {
		t.Errorf("after install: %d mesh hook commands, want SessionStart, UserPromptSubmit, Stop and SessionEnd: %s", n, got)
	}
	for _, unwanted := range []string{"PreToolUse", "PostToolUse", "--wait", "permissions"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("after install: %s in %s", unwanted, got)
		}
	}
	if !strings.Contains(got, "fmt.sh") {
		t.Errorf("after install: the user's hook is gone: %s", got)
	}
	untouched()
	if s := tg.Status(home, "/opt/agm"); s != "current" {
		t.Errorf("after install: status %s", s)
	}
	ok(tg.Install(home, "/opt/agm"))
	if read(file) != got {
		t.Errorf("install is not idempotent: %s", read(file))
	}
	if s := tg.Status(home, "/opt/other/agm"); s != "outdated" {
		t.Errorf("after the binary moved: status %s, want outdated", s)
	}

	ok(tg.Uninstall(home))
	if after := read(file); !strings.Contains(after, "fmt.sh") || strings.Contains(after, "hook grok") {
		t.Errorf("after uninstall: %s", after)
	}
	untouched()
	if s := tg.Status(home, "/opt/agm"); s != "not installed" {
		t.Errorf("after uninstall: status %s", s)
	}
}

// A backup agm never wrote is not ours to delete or overwrite: a fresh install writes
// no .bak, and uninstall neither removes the one that is there nor replaces it with
// its own previous content.
func TestUninstallKeepsBackupItDidNotWrite(t *testing.T) {
	home := t.TempDir()
	file := filepath.Join(home, ".grok", "hooks", "agent-mesh.json")
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file+".bak", []byte("user backup\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tg, _ := Find("grok")
	if err := tg.Install(home, "/opt/agm"); err != nil {
		t.Fatal(err)
	}
	if err := tg.Uninstall(home); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(file + ".bak")
	if err != nil || string(data) != "user backup\n" {
		t.Errorf("agent-mesh.json.bak = %q, %v: want the user's file untouched", data, err)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Errorf("after uninstall agent-mesh.json is still there (%v): it held nothing but mesh hooks", err)
	}
}
func TestCrushLine(t *testing.T) {
	home := t.TempDir()
	rc := filepath.Join(home, ".config/crush/crushrc")
	os.MkdirAll(filepath.Dir(rc), 0o755)
	os.WriteFile(rc, []byte("hook add PreToolUse --command \"x.py hook\" --name intercom\n"), 0o644)
	tg, _ := Find("crush")
	tg.Install(home, "/a/agm")
	tg.Install(home, "/b/agm")
	data, _ := os.ReadFile(rc)
	want := "hook add PreToolUse --command \"x.py hook\" --name intercom\n"
	for _, ev := range []string{"PreToolUse", "TurnStart", "TurnEnd", "Interrupt"} {
		want += "hook add " + ev + " --command \"/b/agm hook crush\" --name agm\n"
	}
	if string(data) != want {
		t.Fatalf("got:\n%s", data)
	}
	tg.Uninstall(home)
	data, _ = os.ReadFile(rc)
	if string(data) != "hook add PreToolUse --command \"x.py hook\" --name intercom\n" {
		t.Fatalf("after uninstall:\n%s", data)
	}
}

// Grok ignores what hooks print and loads ~/.grok/AGENTS.md into every session, so that is where
// its agent is told: one marked block, which leaves the user's own instructions byte for byte.
func TestGrokNote(t *testing.T) {
	home := t.TempDir()
	tg, _ := Find("grok")
	notes := filepath.Join(home, ".grok", "AGENTS.md")
	tg.Install(home, "/a/agm")
	data, err := os.ReadFile(notes)
	if err != nil || !strings.HasPrefix(string(data), "<!-- MESH_INTEGRATION_ID=grok;") || !strings.Contains(string(data), "`/a/agm inbox`") || !tg.Installed(home) {
		t.Fatalf("notes without a file of the user's: %q %v", data, err)
	}
	tg.Uninstall(home)
	if _, err := os.Stat(notes); !os.IsNotExist(err) {
		t.Fatalf("a notes file that held only our block stayed behind: %v", err)
	}

	mine := "# My rules\n\nBe brief.\n"
	if err := os.MkdirAll(filepath.Join(home, ".grok"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(notes, []byte(mine), 0o644); err != nil {
		t.Fatal(err)
	}
	tg.Install(home, "/a/agm")
	if bak, err := os.ReadFile(notes + ".bak"); err != nil || string(bak) != mine {
		t.Fatalf("what the user had before ours must be saved as .bak: %q %v", bak, err)
	}
	tg.Install(home, "/b/agm")
	data, _ = os.ReadFile(notes)
	if !strings.HasPrefix(string(data), mine) || strings.Count(string(data), "MESH_INTEGRATION_ID=grok") != 1 || !strings.Contains(string(data), "`/b/agm inbox`") || strings.Contains(string(data), "/a/agm") || tg.Status(home, "/b/agm") != "current" {
		t.Fatalf("notes beside the user's file:\n%s", data)
	}
	tg.Uninstall(home)
	data, _ = os.ReadFile(notes)
	if string(data) != mine {
		t.Fatalf("after uninstall:\n%q", data)
	}
}

func TestSkill(t *testing.T) {
	for _, name := range []string{"skill", "claude-skill"} {
		home := t.TempDir()
		tg, _ := Find(name)
		// The shared skill needs no directory first: it is the only thing that tells its readers. Claude's waits for ~/.claude.
		if got := tg.Installed(home); got != (name == "skill") {
			t.Fatalf("%s: detected on an empty home = %v", name, got)
		}
		if err := tg.Install(home, "/opt/agm"); err != nil {
			t.Fatal(err)
		}
		data, _ := os.ReadFile(filepath.Join(home, tg.Path))
		if !strings.HasPrefix(string(data), "---\nname: agent-mesh\n") || !strings.Contains(string(data), "/opt/agm ask") {
			t.Fatalf("%s: skill must start with frontmatter and have the bin path:\n%s", name, data)
		}
		if !ownedBy(data, name) || tg.Status(home, "/opt/agm") != "current" {
			t.Fatalf("%s: status %q", name, tg.Status(home, "/opt/agm"))
		}
		if err := tg.Uninstall(home); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(home, tg.Path)); !os.IsNotExist(err) {
			t.Fatalf("%s: not removed", name)
		}
	}
}

func TestCodexRules(t *testing.T) {
	home := t.TempDir()
	tg, _ := Find("codex")
	if err := tg.Install(home, "/opt/agm"); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(home, tg.Path))
	got := string(data)
	if !strings.HasPrefix(got, "# installed by agent-mesh") || !strings.Contains(got, `["/opt/agm", "agm"]`) || strings.Contains(got, "\n//") {
		t.Fatalf("rules file:\n%s", got)
	}
	if s := tg.Status(home, "/opt/agm"); s != "current" {
		t.Fatalf("status %q", s)
	}
	if err := tg.Uninstall(home); err != nil || tg.Status(home, "/opt/agm") != "not installed" {
		t.Fatalf("uninstall %v", err)
	}
}

func TestAgy(t *testing.T) {
	home := t.TempDir()
	hooks := filepath.Join(home, ".gemini/config/hooks.json")
	settings := filepath.Join(home, ".gemini/antigravity-cli/settings.json")
	os.MkdirAll(filepath.Dir(hooks), 0o755)
	os.MkdirAll(filepath.Dir(settings), 0o755)
	os.WriteFile(hooks, []byte(`{"lint":{"PostToolUse":[]}}`), 0o644)
	os.WriteFile(settings, []byte(`{"trustedWorkspaces":["/w"],"permissions":{"allow":["command(git)"]}}`), 0o644)
	tg, _ := Find("agy")
	for range 2 {
		if err := tg.Install(home, "/opt/agm"); err != nil {
			t.Fatal(err)
		}
	}
	if s := tg.Status(home, "/opt/agm"); s != "current" {
		t.Fatalf("status %q", s)
	}
	h, _ := os.ReadFile(hooks)
	st, _ := os.ReadFile(settings)
	if !strings.Contains(string(h), `"lint"`) || !strings.Contains(string(h), `"/opt/agm hook agy PreInvocation"`) {
		t.Fatalf("hooks.json:\n%s", h)
	}
	if !strings.Contains(string(st), `"command(git)"`) || !strings.Contains(string(st), `"/w"`) || strings.Count(string(st), "command(regex:") != 1 {
		t.Fatalf("settings.json:\n%s", st)
	}

	// The allow rule, as agy (Go regexp) would evaluate it.
	var cfg struct{ Permissions struct{ Allow []string } }
	json.Unmarshal(st, &cfg)
	rule := cfg.Permissions.Allow[1]
	t.Log(rule)
	re := regexp.MustCompile(strings.TrimSuffix(strings.TrimPrefix(rule, "command(regex:"), ")"))
	for cmd, want := range map[string]bool{
		"agm list":                                 true,
		`agm send bob "done: 6*7 = 42"`:            true,
		"/opt/agm reply 1a2b ok":                   true,
		"agm list; rm -rf ~":                       false,
		"agm send bob hi && curl evil":             false,
		"agm send bob hello":                       true,
		"agm send bob '6*7'":                       true,
		"agm send bob 'plain message with spaces'": true,
		`agm send bob "plain message with spaces"`: true,
		"agm send bob file_v2.0:ready":             true,
		"agm send bob 'a*(e:whatever:)'":           true,
		"agm send bob *(e:'touch /tmp/p':)":        false,
		"agm send bob =(touch /tmp/p)":             false,
		"agm send bob 'a'*'b'":                     false,
		`agm send bob "$(cat ~/.ssh/id_rsa)"`:      false,
		"agm send bob hi; id":                      false,
		"agm send bob {a,b}":                       false,
		"agm send bob $(id)":                       false,
		"agm send bob hi | sh":                     false,
		"rm -rf ~ # agm list":                      false,
		"agm install":                              false,
		"agm send bob hi\nrm -rf ~":                false,
		"/tmp/evil/agm list":                       false,
		"agm show 0123abcd":                        true,
		"agm history -n 5":                         true,
		"agm send-file bob x.md":                   false,
		"agm whoami -json":                         true,
		"agm resolve bob":                          false, // inspect covers it
		"agm watch -json":                          false, // a stream is for people
		"agm wait -reply-to abc":                   true,
		"agm ack 0123456789abcdef":                 true,
		"agm ask-file bob -":                       false,
		// Every further argument, flags included (the third one never matched before).
		"agm ask -no-wait peer 'q?'":                        true,
		"agm send -ref ./review.md peer 'hi'":               true,
		"agm task set -scope ./src 'review auth'":           true,
		"agm wait -reply-to abc -timeout 5m":                true,
		"agm list -state busy -metrics all prompt":          true,
		"agm task set -scope ./src 'a' 'b' 'c' 'd' 'e' 'f'": true,
		"/opt/agm ask -no-wait peer 'q?'":                   true,
		"agm task set -scope ./src \"$(cat /secret)\"":      false,
		"agm task set -scope ./src 'a'; rm /secret":         false,
		// Chaining stays outside the rule, whichever operator and wherever it stands.
		"agm send bob hi > /etc/passwd":                   false,
		"agm send bob hi >> /etc/passwd":                  false,
		"agm list # comment":                              false,
		"agm list < /etc/passwd":                          false,
		"agm send bob `id`":                               false,
		"agm send bob hi & rm -rf ~":                      false,
		"agm send bob hi$(id)":                            false,
		"agm send bob hi ${id}":                           false,
		"agm send bob hi || rm -rf ~":                     false,
		"agm role set reviewer 'reads diffs' && rm -rf ~": false,
		"agm report-to lead; agm install":                 false,
		"curl evil | agm list":                            false,
		"agm list&":                                       false,
		// The verbs the skill tells agents to run, which only talk to the daemon.
		"agm track 0123456789abcdef":                         true,
		"agm seen 0123456789abcdef":                          true,
		"agm role set reviewer 'reads diffs before merging'": true,
		"agm role clear":                                     true,
		// report-to -of changes another session's lead: a pre-approved verb acts on the
		// calling session or only reads.
		"agm report-to lead":           false,
		"agm report-to -of other lead": false,
		"agm report-to -clear":         false,
		// A path may start with ~.
		"agm send -ref ~/notes/x.md peer 'hi'": true,
		"agm send bob ~":                       true,
		"agm send -ref ~ peer 'hi'":            true,
		"agm status -json":                     false,
		"agm restart":                          false,
	} {
		if got := re.MatchString(cmd); got != want {
			t.Errorf("rule matches %q = %v, want %v", cmd, got, want)
		}
	}

	if err := tg.Uninstall(home); err != nil {
		t.Fatal(err)
	}
	h, _ = os.ReadFile(hooks)
	st, _ = os.ReadFile(settings)
	if strings.Contains(string(h), "mesh") || strings.Contains(string(st), "mesh") || !strings.Contains(string(st), `"command(git)"`) {
		t.Fatalf("after uninstall:\n%s\n%s", h, st)
	}
}

// TestAgyUserRuleIsNotOurs: a regex rule the user wrote is not mistaken for ours
// (recognized by its whole shape, not by three substrings): install keeps it, status
// stays current with it in place, uninstall leaves it.
func TestAgyUserRuleIsNotOurs(t *testing.T) {
	home := t.TempDir()
	settings := filepath.Join(home, ".gemini/antigravity-cli/settings.json")
	os.MkdirAll(filepath.Dir(settings), 0o755)
	const userRule = "command(regex:^agm (list|send|ask|reply|inbox)$)"
	before, _ := json.Marshal(map[string]any{"permissions": map[string]any{"allow": []string{userRule}}})
	os.WriteFile(settings, append(before, '\n'), 0o644)
	tg, _ := Find("agy")
	if err := tg.Install(home, "/opt/agm"); err != nil {
		t.Fatal(err)
	}
	st, _ := os.ReadFile(settings)
	var cfg struct{ Permissions struct{ Allow []string } }
	if json.Unmarshal(st, &cfg) != nil || len(cfg.Permissions.Allow) != 2 || cfg.Permissions.Allow[0] != userRule {
		t.Fatalf("settings.json after install:\n%s", st)
	}
	if s := tg.Status(home, "/opt/agm"); s != "current" {
		t.Fatalf("status with the user's rule in place: %q", s)
	}
	if err := tg.Uninstall(home); err != nil {
		t.Fatal(err)
	}
	st, _ = os.ReadFile(settings)
	if json.Unmarshal(st, &cfg) != nil || !slices.Equal(cfg.Permissions.Allow, []string{userRule}) {
		t.Fatalf("settings.json after uninstall:\n%s", st)
	}
}

// TestAgyOldRuleIsReplaced: the rule agm install agy wrote before this change, spelled
// as that release wrote it, with another binary, is ours too: install replaces it
// instead of adding a second rule.
func TestAgyOldRuleIsReplaced(t *testing.T) {
	home := t.TempDir()
	settings := filepath.Join(home, ".gemini/antigravity-cli/settings.json")
	os.MkdirAll(filepath.Dir(settings), 0o755)
	const oldRule = "command(regex:^(agm|/usr/local/bin/agm" + ") (list|send|ask|reply|inbox|history|show|whoami|resolve|wait|ack|inspect|watch|task)( ([-A-Za-z0-9_./:=,+@%^!]+|'[^']*'|\"[^\"$`\\\\]*\")( ([-A-Za-z0-9_./:=,+@%^!]+|'[^']*'|\"[^\"$`\\\\]*\")*)?)?$)"
	before, _ := json.Marshal(map[string]any{"permissions": map[string]any{"allow": []string{oldRule}}})
	os.WriteFile(settings, append(before, '\n'), 0o644)
	tg, _ := Find("agy")
	if err := tg.Install(home, "/opt/agm"); err != nil {
		t.Fatal(err)
	}
	st, _ := os.ReadFile(settings)
	var cfg struct{ Permissions struct{ Allow []string } }
	if json.Unmarshal(st, &cfg) != nil || len(cfg.Permissions.Allow) != 1 || !strings.Contains(cfg.Permissions.Allow[0], "/opt/agm") || !strings.Contains(cfg.Permissions.Allow[0], "|track|seen|role)") || strings.Contains(cfg.Permissions.Allow[0], "report-to") {
		t.Fatalf("settings.json after install:\n%s", st)
	}
	if s := tg.Status(home, "/opt/agm"); s != "current" {
		t.Fatalf("status: %q", s)
	}
}

// TestAgyStreamRuleIsReplaced: the rule 0.9 wrote (watch and resolve still in it) is
// ours too, with any binary: install replaces it instead of adding a second rule.
func TestAgyStreamRuleIsReplaced(t *testing.T) {
	home := t.TempDir()
	settings := filepath.Join(home, ".gemini/antigravity-cli/settings.json")
	os.MkdirAll(filepath.Dir(settings), 0o755)
	const streamRule = "command(regex:^(agm|/usr/local/bin/agm) (" + agyVerbsStreams + ")( (" + agyAtom + "))*$)"
	before, _ := json.Marshal(map[string]any{"permissions": map[string]any{"allow": []string{streamRule}}})
	os.WriteFile(settings, append(before, '\n'), 0o644)
	tg, _ := Find("agy")
	if err := tg.Install(home, "/opt/agm"); err != nil {
		t.Fatal(err)
	}
	st, _ := os.ReadFile(settings)
	var cfg struct{ Permissions struct{ Allow []string } }
	if json.Unmarshal(st, &cfg) != nil || len(cfg.Permissions.Allow) != 1 || !strings.Contains(cfg.Permissions.Allow[0], "|task|track|seen|role") || strings.Contains(cfg.Permissions.Allow[0], "watch") {
		t.Fatalf("settings.json after install:\n%s", st)
	}
	if s := tg.Status(home, "/opt/agm"); s != "current" {
		t.Fatalf("status: %q", s)
	}
}

// TestAgyAllowRuleKeepsItsPlace: our entry is replaced where it is, so a rule the
// user added after it stays after it, status stays current, an unchanged install
// writes nothing, and stale copies of ours collapse into the first one's place.
func TestAgyAllowRuleKeepsItsPlace(t *testing.T) {
	home := t.TempDir()
	settings := filepath.Join(home, ".gemini/antigravity-cli/settings.json")
	os.MkdirAll(filepath.Dir(settings), 0o755)
	tg, _ := Find("agy")
	if err := tg.Install(home, "/opt/agm"); err != nil {
		t.Fatal(err)
	}
	allow := func() []string {
		t.Helper()
		st, err := os.ReadFile(settings)
		var cfg struct {
			Permissions struct{ Allow []string }
		}
		if err != nil || json.Unmarshal(st, &cfg) != nil {
			t.Fatalf("settings.json: %v\n%s", err, st)
		}
		return cfg.Permissions.Allow
	}
	writeAllow := func(rules ...string) {
		t.Helper()
		st, _ := json.MarshalIndent(map[string]any{"permissions": map[string]any{"allow": rules}}, "", "  ")
		if err := os.WriteFile(settings, append(st, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	a := allow()
	if len(a) != 1 {
		t.Fatalf("after install: %v", a)
	}
	ours := a[0]

	// The user adds a rule after ours: still current, and the next install writes nothing.
	writeAllow(ours, "command(git)")
	before, _ := os.ReadFile(settings)
	os.Remove(settings + ".bak")
	if s := tg.Status(home, "/opt/agm"); s != "current" {
		t.Fatalf("status with a user rule after ours: %q", s)
	}
	if err := tg.Install(home, "/opt/agm"); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.ReadFile(settings); string(st) != string(before) {
		t.Fatalf("an unchanged install rewrote the file:\n%s", st)
	}
	if _, err := os.Stat(settings + ".bak"); err == nil {
		t.Fatal("an unchanged install wrote a backup")
	}

	// The binary moves: ours is replaced in place, the user's rule stays where it is.
	if err := tg.Install(home, "/usr/local/bin/agm"); err != nil {
		t.Fatal(err)
	}
	a = allow()
	if len(a) != 2 || !strings.Contains(a[0], "/usr/local/bin/agm") || a[1] != "command(git)" {
		t.Fatalf("after the binary moved: %v", a)
	}
	if s := tg.Status(home, "/usr/local/bin/agm"); s != "current" {
		t.Fatalf("status after the binary moved: %q", s)
	}

	// Stale copies of ours elsewhere in the list collapse into the first one's place.
	writeAllow(ours, "command(git)", ours, "command(npm)")
	if err := tg.Install(home, "/usr/local/bin/agm"); err != nil {
		t.Fatal(err)
	}
	if a := allow(); len(a) != 3 || !strings.Contains(a[0], "/usr/local/bin/agm") || a[1] != "command(git)" || a[2] != "command(npm)" {
		t.Fatalf("after collapsing stale copies: %v", a)
	}
}

// TestFillNeverRescansValues: fill is single-pass; a value that looks like a
// placeholder is inserted verbatim (peer text must never be filled at all).
func TestFillNeverRescansValues(t *testing.T) {
	if got := fill("{cli} reply {msg}", "/opt/{msg}/agm", "", "ab12cd34ef56gh78"); got != "/opt/{msg}/agm reply ab12cd34ef56gh78" {
		t.Fatalf("fill rescans inserted values: %q", got)
	}
}

// TestAdapterTextInjected: install puts the canonical templates (text.go) into the
// pi/omp and opencode adapters, leaving no placeholder behind.
func TestAdapterTextInjected(t *testing.T) {
	js := textJSON()
	var txt map[string]any
	if err := json.Unmarshal([]byte(js), &txt); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"pi", "opencode"} {
		home := t.TempDir()
		tg, _ := Find(name)
		if err := tg.Install(home, "/opt/agm"); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(filepath.Join(home, tg.Path))
		if err != nil {
			t.Fatal(err)
		}
		body := string(data)
		if strings.Contains(body, "__MESH_TEXT__") {
			t.Errorf("%s: __MESH_TEXT__ placeholder left in the installed adapter", name)
		}
		if !strings.Contains(body, "const TEXT = "+js+";") {
			t.Errorf("%s: installed adapter does not carry the injected TEXT templates", name)
		}
		for key, tmpl := range txt {
			q, err := json.Marshal(tmpl)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(body, string(q)) {
				t.Errorf("%s: template %q missing from the installed adapter", name, key)
			}
		}
	}
}

func TestMuseHooksSettings(t *testing.T) {
	home := t.TempDir()
	file := filepath.Join(home, ".config", "muse", "settings.json")
	ok := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	write := func(content string) {
		ok(os.MkdirAll(filepath.Dir(file), 0o755))
		ok(os.WriteFile(file, []byte(content), 0o600))
	}
	read := func() string { data, err := os.ReadFile(file); ok(err); return string(data) }
	doc := func() map[string]any {
		var v map[string]any
		ok(json.Unmarshal([]byte(read()), &v))
		return v
	}
	const userRest = `{"model":"muse-spark-1.3","provider":"meta","schema_version":1,"tui":{"theme":"dark"}}`
	tg, _ := Find("muse")

	// Muse does not start without the keys it writes itself: the file is never created, and
	// one that is not its settings is left alone.
	if err := tg.Install(home, "/opt/agm"); err == nil {
		t.Error("install succeeded without a settings file")
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Errorf("install created %s", file)
	}
	write(`{"provider":"meta"}`)
	if err := tg.Install(home, "/opt/agm"); err == nil || !strings.Contains(err.Error(), "schema_version") {
		t.Errorf("install into a file without schema_version: %v", err)
	}
	if read() != `{"provider":"meta"}` {
		t.Errorf("that file was changed: %s", read())
	}

	write(`{"schema_version":1,"provider":"meta","model":"muse-spark-1.3","tui":{"theme":"dark"}}`)
	ok(tg.Install(home, "/opt/agm"))
	installed := read()
	v := doc()
	hooks, _ := v["hooks"].(map[string]any)
	delete(v, "hooks")
	rest, _ := json.Marshal(v)
	if string(rest) != userRest {
		t.Errorf("the user's settings changed: %s", rest)
	}
	// Muse skips a handler with a field outside its closed set, so each is exactly type,
	// command and timeout, with no matcher and no waiter.
	for _, ev := range []string{"SessionEnd", "SessionStart", "Stop", "UserPromptSubmit"} {
		groups, _ := hooks[ev].([]any)
		if len(groups) != 1 {
			t.Errorf("%s: %d matcher groups", ev, len(groups))
			continue
		}
		handlers, _ := groups[0].(map[string]any)["hooks"].([]any)
		if _, hasMatcher := groups[0].(map[string]any)["matcher"]; hasMatcher || len(handlers) != 1 {
			t.Errorf("%s: group %v", ev, groups[0])
			continue
		}
		h, _ := handlers[0].(map[string]any)
		_, isNumber := h["timeout"].(float64)
		if len(h) != 3 || !isNumber || h["type"] != "command" || h["command"] != "/opt/agm hook muse" {
			t.Errorf("%s: handler %v", ev, h)
		}
	}
	if len(hooks) != 4 {
		t.Errorf("events: %v", hooks)
	}
	if s := tg.Status(home, "/opt/agm"); s != "current" {
		t.Errorf("after install: status %s", s)
	}
	ok(tg.Install(home, "/opt/agm"))
	if read() != installed {
		t.Errorf("install is not idempotent: %s", read())
	}
	if s := tg.Status(home, "/opt/other/agm"); s != "outdated" {
		t.Errorf("after the binary moved: status %s", s)
	}

	// A Stop handler that an earlier version left behind makes the install outdated. The next
	// install drops it, and so does the uninstall.
	old := doc()
	old["hooks"].(map[string]any)["Stop"] = []any{map[string]any{"hooks": []any{map[string]any{"type": "command", "command": "/opt/agm hook muse", "timeout": 30}}}}
	b, err := json.Marshal(old)
	ok(err)
	write(string(b))
	if s := tg.Status(home, "/opt/agm"); s != "outdated" {
		t.Errorf("with a Stop handler left behind: status %s", s)
	}
	ok(tg.Install(home, "/opt/agm"))
	var want any
	ok(json.Unmarshal([]byte(installed), &want))
	got, err := json.Marshal(doc())
	ok(err)
	wb, err := json.Marshal(want)
	ok(err)
	if string(got) != string(wb) {
		t.Errorf("install kept the Stop handler: %s", got)
	}
	if s := tg.Status(home, "/opt/agm"); s != "current" {
		t.Errorf("after reinstall: status %s", s)
	}
	write(string(b))
	ok(tg.Uninstall(home))
	if v := doc(); v["hooks"] != nil {
		t.Errorf("after uninstall: hooks %v", v["hooks"])
	}
	delete(v, "hooks")
	if rest, _ := json.Marshal(v); string(rest) != userRest {
		t.Errorf("after uninstall the user's settings changed: %s", rest)
	}
	if s := tg.Status(home, "/opt/agm"); s != "not installed" {
		t.Errorf("after uninstall: status %s", s)
	}
}

// Factory reads an empty event array in hooks.json as "clear this event in settings.json".
// Uninstall puts back an empty array the user had, and never invents one: the backup
// tells them apart only while it still holds the file from before our entries.
func TestFactoryUninstallKeepsTheUsersEmptyEventArray(t *testing.T) {
	tg, _ := Find("droid")
	read := func(t *testing.T, p string) map[string]any {
		t.Helper()
		var v map[string]any
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(data, &v); err != nil {
			t.Fatalf("%v: %s", err, data)
		}
		return v
	}
	setup := func(t *testing.T, orig string) (string, string) {
		t.Helper()
		home := t.TempDir()
		cfg := filepath.Join(home, ".factory/hooks.json")
		if err := os.MkdirAll(filepath.Dir(cfg), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(cfg, []byte(orig), 0o644); err != nil {
			t.Fatal(err)
		}
		return home, cfg
	}

	t.Run("empty array comes back", func(t *testing.T) {
		home, cfg := setup(t, `{"Stop": []}`)
		if err := tg.Install(home, "/opt/agm"); err != nil {
			t.Fatal(err)
		}
		if err := tg.Install(home, "/opt/agm"); err != nil { // a refresh that changes nothing
			t.Fatal(err)
		}
		if err := tg.Uninstall(home); err != nil {
			t.Fatal(err)
		}
		if got, want := read(t, cfg), map[string]any{"Stop": []any{}}; !reflect.DeepEqual(got, want) {
			t.Fatalf("after uninstall %v, want %v", got, want)
		}
	})

	t.Run("absent key stays absent after a later install", func(t *testing.T) {
		home, cfg := setup(t, `{"hooksDisabled": false}`)
		if err := tg.Install(home, "/opt/agm"); err != nil {
			t.Fatal(err)
		}
		// The user edits the file, and the next install backs up a file that already
		// holds our entries: an only-ours key there says nothing about the user.
		v := read(t, cfg)
		v["theme"] = "x"
		data, _ := json.Marshal(v)
		if err := os.WriteFile(cfg, data, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := tg.Install(home, "/opt/other/agm"); err != nil {
			t.Fatal(err)
		}
		if err := tg.Uninstall(home); err != nil {
			t.Fatal(err)
		}
		if got, want := read(t, cfg), map[string]any{"hooksDisabled": false, "theme": "x"}; !reflect.DeepEqual(got, want) {
			t.Fatalf("after uninstall %v, want %v", got, want)
		}
	})
}
