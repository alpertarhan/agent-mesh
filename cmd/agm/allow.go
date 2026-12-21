package main

import (
	"regexp"
	"strings"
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
	if self != "" {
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
	ok, _ := regexp.MatchString(meshCommandPattern(bin, self), cmd)
	return checkBin(bin) == nil && ok
}
