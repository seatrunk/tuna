package spec

import (
	"bufio"
	"io"
	"strings"
)

type Header struct {
	Status      string
	StatusFound bool
	ID          string
	IDFound     bool
}

func ReadHeader(r io.Reader) (Header, error) {
	var h Header
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if strings.HasPrefix(line, "## ") {
			break
		}
		if value, ok := strings.CutPrefix(line, "- **Status:**"); ok {
			h.Status = strings.TrimSpace(value)
			if len(h.Status) >= 2 && strings.HasPrefix(h.Status, "`") && strings.HasSuffix(h.Status, "`") {
				h.Status = h.Status[1 : len(h.Status)-1]
			}
			h.StatusFound = true
		}
		if value, ok := strings.CutPrefix(line, "- **ID:**"); ok {
			h.ID = strings.TrimSpace(value)
			h.IDFound = true
		}
	}
	return h, scanner.Err()
}

func (h Header) Approved() bool {
	return h.Status == "APPROVED"
}

func Check(h Header, specID string) (approved bool, idMatches bool) {
	return h.Approved(), h.IDFound && h.ID == specID
}
