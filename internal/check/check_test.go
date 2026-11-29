package check

import "testing"

func TestPaths(t *testing.T) {
	cases := []struct {
		input string
		want  string
		ok    bool
		dir   bool
	}{
		{"a//b/", "a/b/", true, true},
		{"a/./b", "a/b", true, false},
		{"/x", "", false, false},
		{"C:/x", "", false, false},
		{`a\b`, "", false, false},
		{"../x", "", false, false},
		{"a/../../x", "", false, false},
		{"src/*.go", "", false, false},
		{"", "", false, false},
		{"a/b/../c", "", false, false},
		{"?", "", false, false},
		{"[", "", false, false},
		{"./x", "x", true, false},
		{"x/", "x/", true, true},
		{".", ".", true, false},
		{"./", "./", true, true},
		{"a//./", "a/", true, true},
		{"a/.../b", "a/.../b", true, false},
		{"a:b", "", false, false},
	}
	for _, tc := range cases {
		t.Run(tc.input, func(t *testing.T) {
			got, ok := NormalizePath(tc.input)
			if got != tc.want || ok != tc.ok {
				t.Fatalf("NormalizePath(%q) = (%q, %v), want (%q, %v)", tc.input, got, ok, tc.want, tc.ok)
			}
			if ok && IsDir(got) != tc.dir {
				t.Errorf("IsDir(%q) = %v, want %v", got, IsDir(got), tc.dir)
			}
		})
	}
}

func TestOverlaps(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"a/b", "a/b", true},
		{"a/", "a/", true},
		{"a/", "a/b", true},
		{"a/b", "a/bc", false},
		{"a/", "a/b/c", true},
		{"a/b", "a/c", false},
		{"a/b/", "a/bc", false},
		{"a/", "a/b/", true},
		{"a/b", "a/b/", false},
	}
	for _, tc := range cases {
		t.Run(tc.a+" versus "+tc.b, func(t *testing.T) {
			if got := Overlaps(tc.a, tc.b); got != tc.want {
				t.Errorf("Overlaps(%q, %q) = %v, want %v", tc.a, tc.b, got, tc.want)
			}
			if got := Overlaps(tc.b, tc.a); got != tc.want {
				t.Errorf("Overlaps(%q, %q) = %v, want %v", tc.b, tc.a, got, tc.want)
			}
		})
	}
}

func TestValidVerification(t *testing.T) {
	valid := []string{
		"go test -count=1 ./cmd/tuna",
		"go test ./... -count=1",
		"CGO_ENABLED=0 go build ./cmd/tuna",
		"./scripts/check.sh",
		`test -z "$(gofmt -l .)"`,
		"A=1 _B2= C=x=y go test ./... -count=1",
		"\tgo\ttest ./... ",
		"tool-v1.2_check",
		"7zip check",
		"go test todo",
	}
	invalid := []string{
		"go test ./...", "go vet ./...",
		"-x", "*", "# c", "> f", `"go"`, "'go'", ".hidden",
		"go test.", "true", ": x", "exit 0", "echo ok", "printf x",
		"go test TODO", "go test TBD", "go test FIXME",
		"go\ntest", "go\rtest", "", " \t ", "A=1", "A=1 B=2",
		"A=1 true", "A=1 -x", "1A=1 go test", "A-B=1 go test",
		"=1 go test", "/bin/go test", "tools/check", "gö test",
		"A=TODO go test", "go; test",
	}
	for _, s := range valid {
		t.Run("valid "+s, func(t *testing.T) {
			if ok, reason := ValidVerification(s); !ok || reason != "" {
				t.Errorf("ValidVerification(%q) = (%v, %q), want (true, empty reason)", s, ok, reason)
			}
		})
	}
	for _, s := range invalid {
		t.Run("invalid "+s, func(t *testing.T) {
			if ok, reason := ValidVerification(s); ok || reason == "" {
				t.Errorf("ValidVerification(%q) = (%v, %q), want (false, nonempty reason)", s, ok, reason)
			}
		})
	}
}

func TestVerificationTrailingPeriod(t *testing.T) {
	for _, s := range []string{"go test ./...", "go vet ./...", "go test."} {
		if ok, reason := ValidVerification(s); ok || reason != "verification must not end with a period" {
			t.Errorf("ValidVerification(%q) = (%v, %q), want rejection for trailing period", s, ok, reason)
		}
	}
}
