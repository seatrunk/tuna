package check

import (
	"path"
	"regexp"
	"strings"
)

var assignmentPrefix = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)
var commandName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]*$`)

func NormalizePath(p string) (normalized string, ok bool) {
	if p == "" || strings.HasPrefix(p, "/") || strings.ContainsAny(p, `\:*?[`) {
		return "", false
	}
	for _, segment := range strings.Split(p, "/") {
		if segment == ".." {
			return "", false
		}
	}
	dir := strings.HasSuffix(p, "/")
	normalized = path.Clean(p)
	if dir {
		normalized += "/"
	}
	return normalized, true
}

func IsDir(normalized string) bool {
	return strings.HasSuffix(normalized, "/")
}

func Overlaps(a, b string) bool {
	return a == b || IsDir(a) && strings.HasPrefix(b, a) || IsDir(b) && strings.HasPrefix(a, b)
}

func ValidVerification(s string) (ok bool, reason string) {
	if strings.ContainsAny(s, "\n\r") {
		return false, "verification must be a single line"
	}
	tokens := strings.Fields(s)
	if len(tokens) == 0 {
		return false, "verification must not be empty"
	}
	if strings.HasSuffix(s, ".") {
		return false, "verification must not end with a period"
	}
	for _, marker := range []string{"TODO", "TBD", "FIXME"} {
		if strings.Contains(s, marker) {
			return false, "verification contains " + marker
		}
	}
	for len(tokens) > 0 && assignmentPrefix.MatchString(tokens[0]) {
		tokens = tokens[1:]
	}
	if len(tokens) == 0 {
		return false, "verification must contain a command"
	}
	command := tokens[0]
	switch command {
	case "true", ":", "exit", "echo", "printf":
		return false, "verification command is not allowed: " + command
	}
	if !strings.HasPrefix(command, "./") && !commandName.MatchString(command) {
		return false, "verification command has invalid syntax"
	}
	return true, ""
}
