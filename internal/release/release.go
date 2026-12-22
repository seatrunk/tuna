package release

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

var (
	tagPattern       = regexp.MustCompile(`^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)
	referencePattern = regexp.MustCompile(`^\[[^]]+\]:\s`)
)

type heading struct {
	index      int
	version    string
	date       string
	unreleased bool
}

func normalize(data []byte) string {
	return strings.ReplaceAll(string(data), "\r\n", "\n")
}

func validNumber(part string) bool {
	if part == "" {
		return false
	}
	if len(part) > 1 && part[0] == '0' {
		return false
	}
	for i := 0; i < len(part); i++ {
		if part[i] < '0' || part[i] > '9' {
			return false
		}
	}
	return true
}

func validIdentifierList(value string, prerelease bool) bool {
	if value == "" {
		return false
	}
	for _, part := range strings.Split(value, ".") {
		if part == "" {
			return false
		}
		for i := 0; i < len(part); i++ {
			c := part[i]
			if (c < '0' || c > '9') && (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && c != '-' {
				return false
			}
		}
		if prerelease {
			numeric := true
			for i := 0; i < len(part); i++ {
				if part[i] < '0' || part[i] > '9' {
					numeric = false
					break
				}
			}
			if numeric && len(part) > 1 && part[0] == '0' {
				return false
			}
		}
	}
	return true
}

func validSemVer(value string) bool {
	if value == "" {
		return false
	}
	if index := strings.IndexByte(value, '+'); index >= 0 {
		if !validIdentifierList(value[index+1:], false) {
			return false
		}
		value = value[:index]
	}
	if index := strings.IndexByte(value, '-'); index >= 0 {
		if !validIdentifierList(value[index+1:], true) {
			return false
		}
		value = value[:index]
	}
	parts := strings.Split(value, ".")
	if len(parts) != 3 {
		return false
	}
	for _, part := range parts {
		if !validNumber(part) {
			return false
		}
	}
	return true
}

func validDate(value string) bool {
	if len(value) != 10 || value[4] != '-' || value[7] != '-' {
		return false
	}
	for i := 0; i < len(value); i++ {
		if i == 4 || i == 7 {
			continue
		}
		if value[i] < '0' || value[i] > '9' {
			return false
		}
	}
	_, err := time.Parse("2006-01-02", value)
	return err == nil
}

func parseHeading(line string) (heading, error) {
	if line == "## [Unreleased]" {
		return heading{unreleased: true}, nil
	}
	if !strings.HasPrefix(line, "## [") {
		return heading{}, fmt.Errorf("invalid heading %q", line)
	}
	closeIndex := strings.IndexByte(line[4:], ']')
	if closeIndex < 0 {
		return heading{}, fmt.Errorf("invalid heading %q", line)
	}
	closeIndex += 4
	version := line[4:closeIndex]
	if !validSemVer(version) {
		return heading{}, fmt.Errorf("invalid version %q", version)
	}
	rest := line[closeIndex+1:]
	if len(rest) != 13 || !strings.HasPrefix(rest, " - ") {
		return heading{}, fmt.Errorf("invalid heading %q", line)
	}
	date := rest[3:]
	if !validDate(date) {
		return heading{}, fmt.Errorf("invalid date %q", date)
	}
	return heading{version: version, date: date}, nil
}

func openingFence(line string) (byte, int, bool) {
	spaces := 0
	for spaces < len(line) && spaces < 3 && line[spaces] == ' ' {
		spaces++
	}
	if spaces >= len(line) {
		return 0, 0, false
	}
	marker := line[spaces]
	if marker != '`' && marker != '~' {
		return 0, 0, false
	}
	end := spaces
	for end < len(line) && line[end] == marker {
		end++
	}
	length := end - spaces
	if length < 3 {
		return 0, 0, false
	}
	if marker == '`' && strings.IndexByte(line[end:], '`') >= 0 {
		return 0, 0, false
	}
	return marker, length, true
}

func closingFence(line string, marker byte, length int) bool {
	spaces := 0
	for spaces < len(line) && spaces < 3 && line[spaces] == ' ' {
		spaces++
	}
	end := spaces
	for end < len(line) && line[end] == marker {
		end++
	}
	if end-spaces < length {
		return false
	}
	for i := end; i < len(line); i++ {
		if line[i] != ' ' && line[i] != '\t' {
			return false
		}
	}
	return true
}

func codeMask(lines []string) []bool {
	mask := make([]bool, len(lines))
	var openMarker byte
	openLength := 0
	for i, line := range lines {
		if openMarker == 0 {
			if marker, length, ok := openingFence(line); ok {
				openMarker = marker
				openLength = length
				mask[i] = true
			}
			continue
		}
		mask[i] = true
		if closingFence(line, openMarker, openLength) {
			openMarker = 0
			openLength = 0
		}
	}
	return mask
}

func headingIndexes(lines []string, mask []bool) []int {
	var indexes []int
	for i, line := range lines {
		if mask[i] {
			continue
		}
		if strings.HasPrefix(line, "## ") {
			indexes = append(indexes, i)
		}
	}
	return indexes
}

func sectionBody(lines []string, mask []bool, start int) string {
	var body []string
	for i := start + 1; i < len(lines); i++ {
		if !mask[i] && (strings.HasPrefix(lines[i], "## ") || referencePattern.MatchString(lines[i])) {
			break
		}
		body = append(body, lines[i])
	}
	return strings.Join(body, "\n")
}

func ExtractSection(data []byte, tag string) (string, error) {
	if !tagPattern.MatchString(tag) {
		return "", fmt.Errorf("invalid tag %q: expected vMAJOR.MINOR.PATCH", tag)
	}
	version := strings.TrimPrefix(tag, "v")
	lines := strings.Split(normalize(data), "\n")
	mask := codeMask(lines)
	found := false
	target := -1
	for _, index := range headingIndexes(lines, mask) {
		line := lines[index]
		if !strings.HasPrefix(line, "## [") {
			continue
		}
		closeIndex := strings.IndexByte(line[4:], ']')
		if closeIndex < 0 || line[4:4+closeIndex] != version {
			continue
		}
		parsed, err := parseHeading(line)
		if err != nil {
			return "", err
		}
		if parsed.unreleased || parsed.version != version {
			continue
		}
		if found {
			return "", fmt.Errorf("duplicate section for %s", version)
		}
		found = true
		target = index
	}
	if !found {
		return "", fmt.Errorf("section for %s not found", version)
	}
	body := strings.TrimSpace(sectionBody(lines, mask, target))
	if body == "" {
		return "", fmt.Errorf("section for %s is empty", version)
	}
	return body + "\n", nil
}

func ValidateChangelog(data []byte) error {
	lines := strings.Split(normalize(data), "\n")
	mask := codeMask(lines)
	indexes := headingIndexes(lines, mask)
	unreleasedCount := 0
	seen := make(map[string]int)
	var headings []heading
	for _, index := range indexes {
		parsed, err := parseHeading(lines[index])
		if err != nil {
			return fmt.Errorf("line %d: %w", index+1, err)
		}
		parsed.index = index
		headings = append(headings, parsed)
		if parsed.unreleased {
			unreleasedCount++
			if unreleasedCount > 1 {
				return fmt.Errorf("line %d: duplicate [Unreleased] section", index+1)
			}
			continue
		}
		if first, exists := seen[parsed.version]; exists {
			return fmt.Errorf("line %d: duplicate version %s (first at line %d)", index+1, parsed.version, first)
		}
		seen[parsed.version] = index + 1
	}
	if unreleasedCount != 1 {
		return fmt.Errorf("expected exactly one [Unreleased] section, found %d", unreleasedCount)
	}
	for _, parsed := range headings {
		if parsed.unreleased {
			continue
		}
		body := strings.TrimSpace(sectionBody(lines, mask, parsed.index))
		if body == "" {
			return fmt.Errorf("line %d: section %s is empty", parsed.index+1, parsed.version)
		}
	}
	return nil
}
