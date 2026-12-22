package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// Exercise the real parser without a shell. A deliberately invalid origin stops
// every example after argument validation and before credentials or transfers.
func TestSkillCommands(t *testing.T) {
	doc, err := os.ReadFile("../../skills/matvenus/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("MATVENUS_API_URL", "://")
	t.Setenv("MATVENUS_API_KEY", "")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("APPDATA", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	const id = "00000000-0000-4000-8000-000000000001"
	examples := regexp.MustCompile("`matvenus ([^`\\n]+)`").FindAllSubmatch(doc, -1)
	submit := false
	for _, example := range examples {
		command := string(example[1])
		if command == "login" { // Interactive instruction for the user.
			continue
		}
		args := strings.Fields(command)
		if len(args) < 3 || args[0] != "--json" || slices.Contains(args, "--api-url") {
			t.Fatalf("expected JSON and the configured origin: %s", command)
		}
		switch args[1] {
		case "jobs", "tools", "files", "quotes":
		case "auth", "config":
			if command != "--json auth status" && command != "--json config show" {
				t.Fatalf("unexpected configuration change: %s", command)
			}
		default:
			t.Fatalf("unexpected skill action: %s", command)
		}
		if args[1] == "jobs" && args[2] == "submit" {
			submit = true
			if !slices.Contains(args, "--submission-key") {
				t.Error("a replay needs the original submission key")
			}
		}
		for i, arg := range args {
			switch arg {
			case "JOB_ID", "FILE_ID":
				args[i] = id
			case "TOOL_ID":
				args[i] = "example"
			}
		}
		var out bytes.Buffer
		code := run(args, &out, io.Discard)
		var response struct{ Error struct{ Code string } }
		if json.Unmarshal(out.Bytes(), &response) != nil || code != 2 || response.Error.Code != "CLI_CONFIG_ERROR" {
			t.Errorf("%s: expected origin validation, got exit %d and %s", command, code, out.String())
		}
	}
	if !submit {
		t.Fatal("missing replayable submission example")
	}
}
