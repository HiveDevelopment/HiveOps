// Package plugintest has a small plugin in a real plugin file, for tests. The test
// program itself is the plugin program: call Main from TestMain.
package plugintest

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/HiveSoftware/HiveOps/internal/chat"
	"github.com/HiveSoftware/HiveOps/internal/ingestion"
	"github.com/HiveSoftware/HiveOps/internal/plugin"
)

const ID = "sample"

// Sample can do, and do wrong, everything that a plugin can.
var Sample = plugin.Definition{
	ID: ID, Name: "Sample", Version: "1.2", Author: "Tests", Text: "For tests.",
	Fields: []plugin.Field{
		{Key: "board", Label: "Board", Kind: plugin.KindSwitch, Default: true},
		{Key: "mode", Label: "Mode", Kind: plugin.KindText, Default: "good", Min: 1, Max: 20},
	},
	Open: func(h plugin.Host, raw json.RawMessage) (plugin.Instance, error) {
		var v struct {
			Board bool
			Mode  string
		}
		if err := json.Unmarshal(raw, &v); err != nil {
			return plugin.Instance{}, err
		}
		if v.Mode == "refused" {
			return plugin.Instance{}, plugin.Refuse("this mode is refused")
		}
		lines := make(chan string, 10)
		i := plugin.Instance{Replaces: []string{plugin.PagePlayerStats},
			Run: func(ctx context.Context) error {
				if v.Mode == "stops" {
					return errors.New("it stopped")
				}
				if err := h.Store.PluginTables(ctx, ID, [][]string{{`CREATE TABLE IF NOT EXISTS sample_notes(id INTEGER PRIMARY KEY)`}}); err != nil {
					return err
				}
				h.Log.Info("the sample runs", "mode", v.Mode)
				<-ctx.Done()
				return nil
			},
			Live: func(_ context.Context, line ingestion.Line) { lines <- line.ServerID + " " + line.Message },
			Commands: []chat.Extra{{Name: "sample", Run: func(_ context.Context, c chat.Caller) error {
				if c.Arguments == "" {
					return chat.Refuse("say who")
				}
				_, name, err := c.Find(c.Arguments)
				if err != nil {
					return err
				}
				return c.Tell("found "+name, "by "+c.Name)
			}}},
			Data: func(_ context.Context, r plugin.Request) (any, error) {
				switch r.Path {
				case "servers":
					if r.Query.Get("bad") != "" {
						return nil, plugin.PageError{Status: 400, Text: "that is not right"}
					}
					return map[string]any{"servers": r.Servers, "public": r.Public, "settings": r.May != nil && r.May("plugins.configure")}, nil
				case plugin.PreviewPath:
					if r.Query.Get("page") != plugin.PageLeaderboard || r.Query.Get("part") != "match/1" {
						return nil, plugin.PageError{Status: 404, Text: "page not found"}
					}
					return plugin.Preview{Title: "Match <1>", Description: r.Servers[0].Name, Map: "mp_rust", Kicker: "Final", Rows: []plugin.PreviewFact{{Label: "Alice", Value: "3"}}}, nil
				case "line":
					return <-lines, nil
				case "panic":
					panic("private text")
				case "crash":
					os.Exit(3)
				}
				return nil, plugin.PageError{Status: 404, Text: "page not found"}
			},
			Change: func(_ context.Context, r plugin.Request, body json.RawMessage) (any, error) {
				if !r.May("plugins.manage") {
					return nil, plugin.PageError{Status: 403, Text: "permission denied"}
				}
				return body, nil
			},
		}
		if v.Board {
			i.Replaces = append(i.Replaces, plugin.PageLeaderboard)
		}
		return i, nil
	},
	Command: func(_ context.Context, _ plugin.Host, args []string, out io.Writer) error {
		_, err := io.WriteString(out, "said "+strings.Join(args, "+")+"\n")
		return err
	},
}

// Main runs the tests, or the plugin when HiveOps started this program as one.
func Main(m *testing.M) {
	if strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe") == ID {
		plugin.Serve(Sample)
		return
	}
	os.Exit(m.Run())
}

// Write puts the plugin file into the plugins folder of a data directory.
func Write(t *testing.T, data string, change func(*plugin.Definition)) string {
	t.Helper()
	// Explicit user-mode emulation runs this program, but the kernel cannot start a
	// second one of the same foreign architecture. Native ARM64 runs these tests.
	if os.Getenv("HIVEOPS_TEST_EMULATED") == "1" {
		t.Skip("a plugin program cannot be started under explicit emulation")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(data, "plugins")
	if err = os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(folder, "sample.zip")
	f, err := os.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	d := Sample
	if change != nil {
		change(&d)
	}
	web := fstest.MapFS{"plugin.js": {Data: []byte("export const sample = 1")}, "plugin.exe": {Data: []byte("x")}}
	if err = plugin.Pack(f, d, map[string]string{runtime.GOOS + "/" + runtime.GOARCH: self}, web); err != nil {
		t.Fatal(err)
	}
	return name
}
