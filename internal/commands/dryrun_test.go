package commands

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// readOnlyPosts are the POST endpoints that only read; they must keep working
// under --dry-run.
var readOnlyPosts = map[string]bool{
	"/metric-aggregates":       true,
	"/flow-values-reports":     true,
	"/campaign-values-reports": true,
	"/segment-values-reports":  true,
	"/template-render":         true,
}

// skipFlags are flags that conflict with others when all are filled.
var skipFlags = map[string]bool{"timeframe": true, "status": true, "channel": true, "send-at": true, "stats": true, "measurements": true}

// flagOverrides give specific flags a value the command can parse.
var flagOverrides = map[string]string{
	"kv flows update --status":            "draft",
	"kv events create --properties":       "{}",
	"kv profiles create --properties":     "{}",
	"kv profiles update --properties":     "{}",
	"kv segments create --definition":     `{"condition_groups":[]}`,
	"kv segments update --definition":     `{"condition_groups":[]}`,
	"kv templates create --editor-type":   "CODE",
	"kv tags assign --resource-type":      "campaign",
	"kv tags remove --resource-type":      "campaign",
	"kv profiles merge --destination":     "y",
	"kv privacy request-deletion --phone": "",
	"kv templates render --context":       "{}",
}

func leafCommands(c *cobra.Command, out *[]*cobra.Command) {
	for _, sub := range c.Commands() {
		if sub.Name() == "help" || sub.Name() == "completion" {
			continue
		}
		if len(sub.Commands()) > 0 {
			leafCommands(sub, out)
			continue
		}
		if sub.Runnable() {
			*out = append(*out, sub)
		}
	}
}

func resetFlags(c *cobra.Command) {
	reset := func(f *pflag.Flag) {
		if sv, ok := f.Value.(pflag.SliceValue); ok {
			_ = sv.Replace(nil)
		} else {
			_ = f.Value.Set(f.DefValue)
		}
		f.Changed = false
	}
	c.Flags().VisitAll(reset)
	c.PersistentFlags().VisitAll(reset)
	rootCmd.PersistentFlags().VisitAll(reset)
}

// TestDryRunSendsNoWrites walks the whole command tree with --dry-run and a
// fake server and fails if any state-changing request reaches it.
func TestDryRunSendsNoWrites(t *testing.T) {
	// Hermetic: the walker runs `kv config ...` leaves, which write the config file.
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("KLAVIYO_API_KEY", "")
	t.Setenv("KV_API_KEY", "")
	var mu sync.Mutex
	var writes []string
	var reads int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Method == http.MethodGet || readOnlyPosts[r.URL.Path] {
			reads++
		} else {
			writes = append(writes, r.Method+" "+r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/vnd.api+json")
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	defer srv.Close()

	origBase := apiBaseURL
	apiBaseURL = srv.URL
	t.Cleanup(func() { apiBaseURL = origBase })

	payload := filepath.Join(t.TempDir(), "payload.json")
	if err := os.WriteFile(payload, []byte(`{"data":{"type":"x","id":"x","attributes":{}}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	var leaves []*cobra.Command
	leafCommands(rootCmd, &leaves)
	if len(leaves) < 50 {
		t.Fatalf("expected the full command tree, found only %d leaves", len(leaves))
	}

	t.Cleanup(func() {
		rootCmd.SetOut(nil)
		rootCmd.SetErr(nil)
	})
	previews := 0
	for _, leaf := range leaves {
		path := strings.Fields(leaf.CommandPath())[1:] // drop "kv"
		// Fill every local flag with a plausible dummy so validation passes.
		var flagArgs []string
		leaf.LocalFlags().VisitAll(func(f *pflag.Flag) {
			if rootCmd.PersistentFlags().Lookup(f.Name) != nil {
				return
			}
			if v, ok := flagOverrides[leaf.CommandPath()+" --"+f.Name]; ok {
				flagArgs = append(flagArgs, "--"+f.Name, v)
				return
			}
			if skipFlags[f.Name] {
				return
			}
			switch f.Value.Type() {
			case "int", "int64":
				flagArgs = append(flagArgs, "--"+f.Name, "1")
			case "bool":
			default:
				if strings.Contains(f.Name, "payload") || strings.Contains(f.Name, "file") {
					flagArgs = append(flagArgs, "--"+f.Name, payload)
				} else {
					flagArgs = append(flagArgs, "--"+f.Name, "x")
				}
			}
		})
		// Find a positional-arg count the command accepts.
		for n := 0; n <= 3; n++ {
			pos := make([]string, n)
			for i := range pos {
				pos[i] = "x"
			}
			if leaf.CommandPath() == "kv campaigns put" && n == 1 {
				pos[0] = payload
			}
			if leaf.CommandPath() == "kv profiles suppress" && n == 1 {
				pos[0] = "user@example.com"
			}
			if leaf.Args != nil && leaf.Args(leaf, pos) != nil {
				continue
			}
			args := append([]string{}, path...)
			args = append(args, pos...)
			args = append(args, flagArgs...)
			args = append(args, "--dry-run", "--yes", "--api-key", "k")

			var out, errb bytes.Buffer
			rootCmd.SetOut(&out)
			rootCmd.SetErr(&errb)
			rootCmd.SetArgs(args)
			beforeWrites := len(writes)
			err := rootCmd.Execute()
			if err != nil && !strings.Contains(err.Error(), "dry-run") {
				t.Logf("%s: %v", leaf.CommandPath(), err)
			}
			if err != nil && strings.Contains(err.Error(), "dry-run") {
				previews++
			}
			if len(writes) != beforeWrites {
				t.Errorf("%s sent a write under --dry-run: %v", leaf.CommandPath(), writes[beforeWrites:])
			}
			resetFlags(leaf)
			break
		}
	}
	if len(writes) > 0 {
		t.Fatalf("state-changing requests reached the server under --dry-run: %v", writes)
	}
	if previews < 45 {
		t.Fatalf("only %d commands reached the client dry-run chokepoint; the walker is not exercising mutating verbs", previews)
	}
	t.Logf("%d leaves, %d dry-run previews, %d reads", len(leaves), previews, reads)
}
