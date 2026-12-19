package commands

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func runKV(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	rootCmd.SetOut(&out)
	rootCmd.SetErr(&bytes.Buffer{})
	rootCmd.SetArgs(args)
	err := rootCmd.Execute()
	resetFlags(configAddCmd)
	return out.String(), err
}

func TestConfigWritesHonourDryRun(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "xdg"))
	t.Setenv("KLAVIYO_API_KEY", "")
	t.Setenv("KV_API_KEY", "")

	// Dry-run add must not create the file.
	out, err := runKV(t, "config", "add", "demo", "--api-key", "pk_example", "--dry-run")
	if err != nil {
		t.Fatalf("add --dry-run: %v", err)
	}
	if !strings.Contains(out, "--dry-run: would add") {
		t.Errorf("missing preview, got %q", out)
	}
	files := func() []string {
		var found []string
		_ = filepath.Walk(home, func(p string, info os.FileInfo, err error) error {
			if err == nil && !info.IsDir() {
				found = append(found, p)
			}
			return nil
		})
		return found
	}
	if got := files(); len(got) != 0 {
		t.Fatalf("dry-run add wrote files: %v", got)
	}

	// Real add, then dry-run use/remove must leave the file byte-identical.
	if _, err := runKV(t, "config", "add", "demo", "--api-key", "pk_example"); err != nil {
		t.Fatalf("add: %v", err)
	}
	if _, err := runKV(t, "config", "add", "other", "--api-key", "pk_example2"); err != nil {
		t.Fatalf("add other: %v", err)
	}
	got := files()
	if len(got) != 1 {
		t.Fatalf("expected one config file, got %v", got)
	}
	before, _ := os.ReadFile(got[0])

	for _, args := range [][]string{
		{"config", "use", "other", "--dry-run"},
		{"config", "remove", "demo", "--dry-run"},
		{"config", "add", "demo", "--api-key", "pk_changed", "--dry-run"},
	} {
		out, err := runKV(t, args...)
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		if !strings.Contains(out, "--dry-run: would") {
			t.Errorf("%v: missing preview, got %q", args, out)
		}
		after, _ := os.ReadFile(got[0])
		if !bytes.Equal(before, after) {
			t.Fatalf("%v modified the config file", args)
		}
		resetFlags(rootCmd)
		dryRunFlag = false
	}
}

func TestConfigDryRunValidatesProject(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "xdg"))
	t.Setenv("KLAVIYO_API_KEY", "")
	t.Setenv("KV_API_KEY", "")

	for _, verb := range []string{"use", "remove"} {
		// No config file: dry-run fails exactly like the real command.
		_, dryErr := runKV(t, "config", verb, "zz-not-a-project", "--dry-run")
		resetFlags(rootCmd)
		dryRunFlag = false
		_, realErr := runKV(t, "config", verb, "zz-not-a-project")
		if dryErr == nil || realErr == nil {
			t.Fatalf("%s: both must fail (dry=%v real=%v)", verb, dryErr, realErr)
		}
		if dryErr.Error() != realErr.Error() {
			t.Errorf("%s: dry-run error %q != real error %q", verb, dryErr, realErr)
		}
	}

	// Config exists but the project does not.
	if _, err := runKV(t, "config", "add", "demo", "--api-key", "pk_example"); err != nil {
		t.Fatalf("add: %v", err)
	}
	for _, verb := range []string{"use", "remove"} {
		_, dryErr := runKV(t, "config", verb, "zz-not-a-project", "--dry-run")
		resetFlags(rootCmd)
		dryRunFlag = false
		_, realErr := runKV(t, "config", verb, "zz-not-a-project")
		if dryErr == nil || realErr == nil || dryErr.Error() != realErr.Error() {
			t.Errorf("%s: dry=%v real=%v", verb, dryErr, realErr)
		}
	}
}
