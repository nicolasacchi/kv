package commands

import (
	"errors"
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/nicolasacchi/kv/internal/client"
)

var (
	optionalPart = regexp.MustCompile(`\[[^\]]*\]`)
	shellWord    = regexp.MustCompile(`"[^"]*"|'[^']*'|\S+`)
	// Not "at least one attribute to update is required": the examples of those
	// verbs show every attribute as "[optional]", and these are removed.
	missingFlag = regexp.MustCompile(`^--.*(is|are) required`)
)

// kvExamples returns the arguments of every line of text that runs kv, with
// continuation lines joined and comments and "[optional]" parts removed.
func kvExamples(text string) [][]string {
	var out [][]string
	for _, line := range strings.Split(strings.ReplaceAll(text, "\\\n", " "), "\n") {
		line, _, _ = strings.Cut(strings.TrimSpace(line), " #")
		if !strings.HasPrefix(line, "kv ") {
			continue
		}
		words := shellWord.FindAllString(optionalPart.ReplaceAllString(line, ""), -1)[1:]
		for i, w := range words {
			words[i] = strings.Trim(w, `"'`)
		}
		out = append(out, words)
	}
	return out
}

// parseExample checks the command, its flags and its arguments without running it.
func parseExample(args []string) error {
	cmd, rest, err := rootCmd.Find(args)
	if err != nil {
		return err
	}
	defer resetFlags(cmd)
	if err := cmd.ParseFlags(rest); err != nil {
		return err
	}
	return cmd.ValidateArgs(cmd.Flags().Args())
}

// Every example in README.md, CLAUDE.md and the help texts must parse, give the
// required flags, and confirm the verbs that refuse to run without --yes; none may have a value that kv refuses. The
// examples run against a fake server, so a verb that gets the gate later is
// covered too; other errors are ignored (the payload files of the examples do
// not exist).
func TestExamplesAreComplete(t *testing.T) {
	sources := map[string]string{}
	for _, name := range []string{"README.md", "CLAUDE.md"} {
		raw, err := os.ReadFile("../../" + name)
		if err != nil {
			t.Fatal(err)
		}
		sources[name] = string(raw)
	}
	var addHelp func(c *cobra.Command)
	addHelp = func(c *cobra.Command) {
		if _, examples, ok := strings.Cut(c.Long, "xamples:\n"); ok {
			sources[c.CommandPath()+" --help"] = examples
		}
		for _, sub := range c.Commands() {
			addHelp(sub)
		}
	}
	addHelp(rootCmd)

	handler := func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{"data":[]}`)) }
	for source, text := range sources {
		examples := kvExamples(text)
		if len(examples) == 0 {
			t.Errorf("%s: no example found", source)
		}
		for _, args := range examples {
			if err := parseExample(args); err != nil {
				t.Errorf("%s: kv %s: %v", source, strings.Join(args, " "), err)
				continue
			}
			_, _, _, err := runAPI(t, handler, args...)
			var apiErr *client.APIError
			if errors.As(err, &apiErr) && apiErr.Kind == "write_locked" {
				t.Errorf("%s: kv %s: needs --yes", source, strings.Join(args, " "))
			}
			if apiErr != nil && apiErr.Kind == "validation" && !strings.Contains(err.Error(), "has no e-mail address") {
				t.Errorf("%s: kv %s: %v", source, strings.Join(args, " "), err)
			}
			if err != nil && missingFlag.MatchString(err.Error()) {
				t.Errorf("%s: kv %s: %v", source, strings.Join(args, " "), err)
			}
		}
	}
}
