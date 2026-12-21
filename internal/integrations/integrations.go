package integrations

import (
	_ "embed"
	"runtime"
	"slices"
	"strconv"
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

const (
	windowsQuoteFrom = "- Quote text with single quotes. Write an apostrophe as `'\"'\"'`."
	windowsQuoteTo   = "- Quote text with single quotes. In PowerShell, write an apostrophe as `''`. In Git Bash, write it as `'\"'\"'` and put `MSYS_NO_PATHCONV=1` in front of `agm`, or Git Bash rewrites path-like text such as `/review`."
)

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
	{Name: "agy", Detect: ".gemini/antigravity-cli", Skill: "skill"},
	{Name: "muse", Detect: ".config/muse", Skill: "skill"},
	{Name: "zcode", Detect: ".zcode/cli", Skill: "skill"},
	{Name: "skill", Path: ".agents/skills/agent-mesh/SKILL.md"},
	{Name: "claude-skill", Path: ".claude/skills/agent-mesh/SKILL.md"},
}

// Find returns the zero Target for an unknown name.
func Find(name string) Target {
	if i := slices.IndexFunc(Targets, func(t Target) bool { return t.Name == name }); i >= 0 {
		return Targets[i]
	}
	return Target{}
}

func (t Target) Render(bin string) string {
	var text string
	switch t.Name {
	case "skill", "claude-skill":
		cmd, doc := bin, skillDoc
		if runtime.GOOS == "windows" { // the shell may be PowerShell or Git Bash: both find agm on PATH, and they quote differently
			cmd = "agm"
			doc = strings.Replace(doc, windowsQuoteFrom, windowsQuoteTo, 1)
		}
		return strings.NewReplacer("__MESH_BIN__", cmd, "MESH_INTEGRATION_ID=skill;", "MESH_INTEGRATION_ID="+t.Name+";").Replace(doc)
	case "pi", "omp":
		text = piAdapter
	case "opencode":
		text = opencodeAdapter
	}
	return "// installed by agent-mesh\n// MESH_INTEGRATION_ID=" + t.Name + "\n" +
		strings.NewReplacer(`"__MESH_BIN__"`, strconv.Quote(bin), "__MESH_HARNESS__", t.Name, "/*__MESH_CONTEXT__*/", contextHelper).Replace(text)
}
