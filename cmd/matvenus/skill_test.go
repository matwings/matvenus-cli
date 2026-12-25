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

// Run setup in an isolated profile and stop remote examples at origin validation.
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
	t.Setenv("USERPROFILE", t.TempDir())
	const productionURL = "https://open.matvenus.com"
	const id = "00000000-0000-4000-8000-000000000001"
	examples := regexp.MustCompile("`matvenus ([^`\\n]+)`").FindAllSubmatch(doc, -1)
	var checkedVersion, checkedHelp, configured, validate, submit, retry, list bool
	for _, example := range examples {
		command := string(example[1])
		if command == "login" { // Interactive instruction for the user.
			continue
		}
		switch command {
		case "--json --help":
			var out bytes.Buffer
			var help struct{ Commands []string }
			if run(strings.Fields(command), &out, io.Discard) != 0 || json.Unmarshal(out.Bytes(), &help) != nil || !slices.Contains(help.Commands, "jobs validate") || slices.Contains(help.Commands, "quotes create") {
				t.Fatalf("incompatible command list: %s", out.String())
			}
			checkedHelp = true
			continue
		case "--json --version":
			var out bytes.Buffer
			var info struct{ Name, Version string }
			if run(strings.Fields(command), &out, io.Discard) != 0 || json.Unmarshal(out.Bytes(), &info) != nil || info.Name != "matvenus" || info.Version != version {
				t.Fatalf("unexpected CLI version response: %s", out.String())
			}
			checkedVersion = true
			continue
		case "--json config set api-url " + productionURL:
			t.Run("configure production site", func(t *testing.T) {
				t.Setenv("MATVENUS_API_URL", "")
				if run(strings.Fields(command), io.Discard, io.Discard) != 0 {
					t.Fatal("cannot configure production site")
				}
				var out bytes.Buffer
				var config struct {
					URL string `json:"api_url"`
				}
				if run([]string{"--json", "config", "show"}, &out, io.Discard) != 0 || json.Unmarshal(out.Bytes(), &config) != nil || config.URL != productionURL {
					t.Fatalf("unexpected saved configuration: %s", out.String())
				}
			})
			configured = true
			continue
		}
		args := strings.Fields(command)
		if len(args) < 3 || args[0] != "--json" || slices.Contains(args, "--api-url") {
			t.Fatalf("expected JSON and the configured origin: %s", command)
		}
		switch args[1] {
		case "jobs", "tools", "files":
		case "auth", "config":
			if command != "--json auth status" && command != "--json config show" {
				t.Fatalf("unexpected configuration change: %s", command)
			}
		default:
			t.Fatalf("unexpected skill action: %s", command)
		}
		if args[1] == "jobs" {
			switch args[2] {
			case "submit":
				if slices.Contains(args, "--submission-key") {
					retry = true
				} else {
					submit = true
				}
			case "validate":
				validate = true
			case "list":
				list = true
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
	if !checkedVersion || !checkedHelp || !configured {
		t.Fatal("missing setup examples")
	}
	if !validate || !submit || !retry || !list {
		t.Fatal("missing validation, direct submission, keyed retry or job lookup example")
	}
}
