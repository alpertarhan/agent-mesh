package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// What spawn launches must not inherit the spawning session's identity: the new
// agent registers as itself.
func TestSpawnLaunchDropsTheSessionIdentity(t *testing.T) {
	dir := t.TempDir()
	recorded := filepath.Join(dir, "env")
	stub := "#!/bin/sh\nenv -0 > '" + recorded + "'\necho '{\"result\":{}}'\n"
	if err := os.WriteFile(filepath.Join(dir, "herdr"), []byte(stub), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	for _, env := range identityEnv {
		t.Setenv(env, "outer-1")
	}
	t.Setenv("AGM_NAME", "acme-agent")

	var tab struct{ X int }
	if err := herdrJSON(&tab, "tab", "create", "--env", "AGM_NAME=acme-agent"); err != nil {
		t.Fatal(err)
	}
	for _, step := range []string{"tab create", "agent start"} {
		if step == "agent start" {
			if err := startAgent("pi", "acme-agent", "p1"); err != nil {
				t.Fatal(err)
			}
		}
		launched, err := os.ReadFile(recorded)
		if err != nil {
			t.Fatal(err)
		}
		seen := map[string]string{}
		for _, kv := range strings.Split(string(launched), "\x00") {
			k, v, _ := strings.Cut(kv, "=")
			seen[k] = v
		}
		for _, env := range identityEnv {
			if _, ok := seen[env]; ok {
				t.Fatalf("%s: the launched process got %s", step, env)
			}
		}
		if seen["AGM_NAME"] != "acme-agent" || seen["PATH"] == "" {
			t.Fatalf("%s: the rest of the environment was not passed: AGM_NAME=%q PATH=%q", step, seen["AGM_NAME"], seen["PATH"])
		}
	}
}
