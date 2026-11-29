package spec

import (
	"bufio"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestReadHeader(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		want     Header
		approved bool
		matches  bool
	}{
		{"approved", "- **ID:** SPEC-001\n- **Status:** APPROVED\n", Header{Status: "APPROVED", StatusFound: true, ID: "SPEC-001", IDFound: true}, true, true},
		{"quoted approved", "- **ID:** SPEC-001\n- **Status:** `APPROVED`", Header{Status: "APPROVED", StatusFound: true, ID: "SPEC-001", IDFound: true}, true, true},
		{"draft", "- **Status:** DRAFT", Header{Status: "DRAFT", StatusFound: true}, false, false},
		{"quoted superseded", "- **Status:** `SUPERSEDED`", Header{Status: "SUPERSEDED", StatusFound: true}, false, false},
		{"extra text", "- **Status:** APPROVED extra", Header{Status: "APPROVED extra", StatusFound: true}, false, false},
		{"quoted extra text", "- **Status:** `APPROVED` extra", Header{Status: "`APPROVED` extra", StatusFound: true}, false, false},
		{"missing status", "- **ID:** SPEC-001", Header{ID: "SPEC-001", IDFound: true}, false, true},
		{"status after heading", "- **ID:** SPEC-001\n## Body\n- **Status:** APPROVED", Header{ID: "SPEC-001", IDFound: true}, false, true},
		{"surrounding whitespace", " \t- **ID:** SPEC-001 \t\n \t- **Status:** `APPROVED` \t\n  ## Body \n- **Status:** DRAFT", Header{Status: "APPROVED", StatusFound: true, ID: "SPEC-001", IDFound: true}, true, true},
		{"different id", "- **ID:** SPEC-002\n- **Status:** APPROVED", Header{Status: "APPROVED", StatusFound: true, ID: "SPEC-002", IDFound: true}, true, false},
		{"missing id", "- **Status:** APPROVED", Header{Status: "APPROVED", StatusFound: true}, true, false},
		{"id after heading", "- **Status:** APPROVED\n## Body\n- **ID:** SPEC-001", Header{Status: "APPROVED", StatusFound: true}, true, false},
		{"empty file", "", Header{}, false, false},
		{"crlf", "# SPEC: Example feature\r\n- **ID:** SPEC-001\r\n- **Status:** `APPROVED`\r\n- **Aprovado por:** Example reviewer em 2000-01-01\r\n\r\n---\r\n\r\n## 1. Objetivo\r\n", Header{Status: "APPROVED", StatusFound: true, ID: "SPEC-001", IDFound: true}, true, true},
		{"case sensitive status", "- **Status:** approved", Header{Status: "approved", StatusFound: true}, false, false},
		{"unpaired backtick", "- **Status:** `APPROVED", Header{Status: "`APPROVED", StatusFound: true}, false, false},
		{"lone backtick", "- **Status:** `", Header{Status: "`", StatusFound: true}, false, false},
		{"empty values", "- **Status:**\n- **ID:**", Header{StatusFound: true, IDFound: true}, false, false},
		{"other heading levels", "# Title\n### Details\n- **Status:** APPROVED\n- **ID:** SPEC-001", Header{Status: "APPROVED", StatusFound: true, ID: "SPEC-001", IDFound: true}, true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, err := ReadHeader(strings.NewReader(tt.input))
			if err != nil {
				t.Fatal(err)
			}
			if h != tt.want {
				t.Fatalf("ReadHeader() = %#v, want %#v", h, tt.want)
			}
			if got := h.Approved(); got != tt.approved {
				t.Errorf("Approved() = %v, want %v", got, tt.approved)
			}
			approved, matches := Check(h, "SPEC-001")
			if approved != tt.approved || matches != tt.matches {
				t.Errorf("Check() = (%v, %v), want (%v, %v)", approved, matches, tt.approved, tt.matches)
			}
		})
	}
}

func TestCheckMissingFields(t *testing.T) {
	approved, matches := Check(Header{}, "")
	if approved || matches {
		t.Fatalf("Check() = (%v, %v), want (false, false)", approved, matches)
	}
}

type failingReader struct {
	err error
}

func (r failingReader) Read([]byte) (int, error) {
	return 0, r.err
}

func TestReadHeaderReadError(t *testing.T) {
	wantErr := errors.New("read failed")
	r := io.MultiReader(strings.NewReader("- **ID:** SPEC-001\n"), failingReader{err: wantErr})
	h, err := ReadHeader(r)
	if !errors.Is(err, wantErr) {
		t.Fatalf("ReadHeader() error = %v, want %v", err, wantErr)
	}
	if h != (Header{ID: "SPEC-001", IDFound: true}) {
		t.Fatalf("ReadHeader() = %#v", h)
	}
}

func TestReadHeaderStopsAtHeading(t *testing.T) {
	r := io.MultiReader(strings.NewReader("- **Status:** APPROVED\n## Body\n"), failingReader{err: errors.New("body must not be read")})
	h, err := ReadHeader(r)
	if err != nil || !h.Approved() {
		t.Fatalf("ReadHeader() = (%#v, %v)", h, err)
	}
}

func TestReadHeaderLongLine(t *testing.T) {
	input := "- **ID:** SPEC-001\n" + strings.Repeat("x", 64*1024+1) + "\n## Body\n"
	h, err := ReadHeader(strings.NewReader(input))
	if !errors.Is(err, bufio.ErrTooLong) {
		t.Fatalf("ReadHeader() error = %v, want %v", err, bufio.ErrTooLong)
	}
	if h != (Header{ID: "SPEC-001", IDFound: true}) {
		t.Fatalf("ReadHeader() = %#v", h)
	}
}
