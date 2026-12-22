package main

import (
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/seatrunk/tuna/internal/release"
)

func run(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("releasecheck", flag.ContinueOnError)
	flags.SetOutput(stderr)
	var tag, changelog, check string
	flags.StringVar(&tag, "tag", "", "")
	flags.StringVar(&changelog, "changelog", "", "")
	flags.StringVar(&check, "check-changelog", "", "")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if flags.NArg() != 0 {
		fmt.Fprintln(stderr, "releasecheck: unexpected positional arguments")
		return 2
	}
	provided := make(map[string]bool)
	flags.Visit(func(f *flag.Flag) {
		provided[f.Name] = true
	})
	if provided["tag"] && provided["check-changelog"] {
		fmt.Fprintln(stderr, "releasecheck: --tag and --check-changelog are mutually exclusive")
		return 2
	}
	if provided["check-changelog"] {
		if provided["changelog"] {
			fmt.Fprintln(stderr, "releasecheck: --check-changelog does not accept --changelog")
			return 2
		}
		if check == "" {
			fmt.Fprintln(stderr, "releasecheck: --check-changelog requires a path")
			return 2
		}
		data, err := os.ReadFile(check)
		if err != nil {
			fmt.Fprintf(stderr, "releasecheck: %v\n", err)
			return 1
		}
		if err := release.ValidateChangelog(data); err != nil {
			fmt.Fprintf(stderr, "releasecheck: %v\n", err)
			return 1
		}
		return 0
	}
	if !provided["tag"] || !provided["changelog"] {
		fmt.Fprintln(stderr, "releasecheck: expected --tag and --changelog, or --check-changelog")
		return 2
	}
	if tag == "" {
		fmt.Fprintln(stderr, "releasecheck: --tag requires a value")
		return 2
	}
	if changelog == "" {
		fmt.Fprintln(stderr, "releasecheck: --changelog requires a path")
		return 2
	}
	data, err := os.ReadFile(changelog)
	if err != nil {
		fmt.Fprintf(stderr, "releasecheck: %v\n", err)
		return 1
	}
	body, err := release.ExtractSection(data, tag)
	if err != nil {
		fmt.Fprintf(stderr, "releasecheck: %v\n", err)
		return 1
	}
	if _, err := io.WriteString(stdout, body); err != nil {
		fmt.Fprintf(stderr, "releasecheck: %v\n", err)
		return 1
	}
	return 0
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}
