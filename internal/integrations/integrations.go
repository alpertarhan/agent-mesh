package integrations

import (
	_ "embed"
	"fmt"
	"slices"
	"strings"
)

//go:embed context.js
var contextHelper string

//go:embed pi.ts
var piAdapter string

//go:embed opencode.js
var opencodeAdapter string

//go:embed skill.md
var skillDoc string

type Target struct {
	Name, Detect, Path, Skill string
}

var Targets = []Target{
	{Name: "pi", Detect: ".pi/agent", Path: ".pi/agent/extensions/agent-mesh.ts", Skill: "skill"},
	{Name: "omp", Detect: ".omp/agent", Path: ".omp/agent/extensions/agent-mesh.ts", Skill: "skill"},
	{Name: "opencode", Detect: ".config/opencode", Path: ".config/opencode/agent-mesh/tui.js", Skill: "skill"},
	{Name: "claude", Detect: ".claude", Skill: "claude-skill"},
	{Name: "codex", Detect: ".codex", Skill: "skill"},
	{Name: "crush", Detect: ".config/crush", Skill: "skill"},
	{Name: "grok", Detect: ".grok", Skill: "skill"},
	{Name: "droid", Detect: ".factory"},
	{Name: "agy", Detect: ".gemini/antigravity-cli"},
	{Name: "muse", Detect: ".config/muse"},
	{Name: "skill", Path: ".agents/skills/agent-mesh/SKILL.md"},
	{Name: "claude-skill", Path: ".claude/skills/agent-mesh/SKILL.md"},
}

func Find(name string) (Target, error) {
	if i := slices.IndexFunc(Targets, func(t Target) bool { return t.Name == name }); i >= 0 {
		return Targets[i], nil
	}
	return Target{}, fmt.Errorf("unknown harness %q", name)
}

func (t Target) Render(bin string) string {
	var text string
	switch t.Name {
	case "skill", "claude-skill":
		return strings.NewReplacer("__MESH_BIN__", bin, "MESH_INTEGRATION_ID=skill;", "MESH_INTEGRATION_ID="+t.Name+";").Replace(skillDoc)
	case "pi", "omp":
		text = piAdapter
	case "opencode":
		text = opencodeAdapter
	}
	const contextToken = "/*__MESH_CONTEXT__*/" // #nosec G101 -- template placeholder
	return "// installed by agent-mesh\n// MESH_INTEGRATION_ID=" + t.Name + "\n" +
		strings.NewReplacer("__MESH_BIN__", bin, "__MESH_HARNESS__", t.Name, contextToken, contextHelper).Replace(text)
}
