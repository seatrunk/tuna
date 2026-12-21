package plan

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestReadmeCanonicalTaskOrder(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	readme := strings.ReplaceAll(string(data), "\r\n", "\n")
	_, section, ok := strings.Cut(readme, "**Canonical formatting:**")
	if !ok {
		t.Fatal("README.md: missing Canonical formatting entry")
	}
	entry, _, _ := strings.Cut(section, "\n\n")
	entry, _, _ = strings.Cut(entry, "\n- ")
	parts := strings.Split(entry, "`")
	if len(parts)%2 == 0 {
		t.Fatal("README.md: unclosed code span in Canonical formatting")
	}
	var documented []string
	for i := 1; i < len(parts); i += 2 {
		if parts[i] != "\\n" {
			documented = append(documented, parts[i])
		}
	}
	if !slices.Equal(documented, taskOrder) {
		t.Errorf("README.md canonical task keys: %v; want taskOrder: %v", documented, taskOrder)
	}
}
