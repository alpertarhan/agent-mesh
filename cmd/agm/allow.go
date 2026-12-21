package main

import (
	"regexp"
	"runtime"
	"strings"
	"unicode"
)

const (
	meshVerbs  = "(send|ask|reply|inbox|list|whoami)"
	meshGap    = `[ \t]+`
	meshBare   = `[-A-Za-z0-9_./:=,+@%]`
	meshQuoted = `|'[^'\\]*'|"[^"$` + "`" + `\\]*"` // fish reads \' in single quotes as a quote
	meshArgs   = "(" + meshGap + "(" + meshBare + meshQuoted + `)+)*[ \t]*$`
)

func meshCommandPattern(bin, self string) string {
	prefix := ""
	if self != "" && !strings.ContainsFunc(self, func(r rune) bool { return r == '\\' || unicode.IsControl(r) }) {
		id := regexp.QuoteMeta("'" + strings.ReplaceAll(self, "'", `'"'"'`) + "'")
		if bare, _ := regexp.MatchString("^"+meshBare+"+$", self); bare {
			q := regexp.QuoteMeta(self)
			id += "|" + q + `|"` + q + `"`
		}
		prefix = "(-as" + meshGap + "(" + id + ")" + meshGap + ")?"
	}
	return "^(" + regexp.QuoteMeta(bin) + ")" + meshGap + prefix + meshVerbs + meshArgs
}

func meshCommandAllowed(cmd, self, bin string) bool {
	if runtime.GOOS == "windows" || checkBin(bin) != nil {
		return false
	}
	ok, _ := regexp.MatchString(meshCommandPattern(bin, self), cmd)
	return ok
}
