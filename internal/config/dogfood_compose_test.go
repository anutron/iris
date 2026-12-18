package config

import (
	"fmt"
	"strings"
	"testing"
)

func TestComposeRegenerationConfig(t *testing.T) {
	const base = "schema_version = 1\n[build]\ncommand = [\"true\"]\n[restart]\nmechanism = \"none\"\n"
	for _, tc := range []struct{ name, paths, command, invalidField string }{
		{"valid", `["cli/guide_content_gen.go", "guides/skills.generated.json"]`, "cd cli && go generate ./...", ""},
		{"empty paths", `[]`, "generate", "paths"},
		{"duplicate", `["out", "out"]`, "generate", "paths"},
		{"outside repo", `["../out"]`, "generate", "paths"},
		{"absolute", `["/out"]`, "generate", "paths"},
		{"git metadata", `[".git/index"]`, "generate", "paths"},
		{"empty command", `["out"]`, " ", "command"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := base + fmt.Sprintf("\n[dogfood.compose.regenerate]\npaths = %s\ncommand = %q\n", tc.paths, tc.command)
			doc, errs, err := DecodeIrisToml([]byte(body), IrisTomlFilename, false)
			if err != nil {
				t.Fatal(err)
			}
			if tc.invalidField == "" {
				if len(errs) != 0 || doc.ComposeRegeneration().Command != tc.command {
					t.Fatalf("doc=%+v errors=%v", doc, errs)
				}
			} else if len(errs) != 1 || !strings.HasSuffix(errs[0].Field, "regenerate."+tc.invalidField) {
				t.Fatalf("expected regeneration error for %q, got %v", tc.invalidField, errs)
			}
		})
	}
}
