package main

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"
)

func TestContractAttachmentFlagScope(t *testing.T) {
	cases := [][]string{
		{"whoami", "--file", "part=path"},
		{"jobs", "list", "--file", "part=path"},
		{"jobs", "submit", "--input", "-", "--file", "payload=path"},
		{"jobs", "submit", "--input", "-", "--file", "part"},
		{"jobs", "submit", "--input", "-", "--file", "part="},
		{"jobs", "submit", "--input", "-", "--file", "=path"},
		{"jobs", "submit", "--input", "-", "--file", "part=one", "--file", "part=two"},
		{"jobs", "submit", "--input", "-", "--file", "bad\r\nname=path"},
	}
	tooMany := []string{"jobs", "submit", "--input", "-"}
	for i := 0; i < 9; i++ {
		tooMany = append(tooMany, "--file", fmt.Sprintf("part%d=path", i))
	}
	cases = append(cases, tooMany)
	for _, args := range cases {
		var out, diag bytes.Buffer
		if code := runInput(context.Background(), append([]string{"--json"}, args...), strings.NewReader("{}"), &out, &diag); code != 2 {
			t.Fatal(args, code, out.String())
		}
	}
}
