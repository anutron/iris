package config

import (
	"fmt"
	"io/fs"
	"strings"
)

type DogfoodBlock struct {
	Compose *DogfoodComposeBlock `toml:"compose" json:"compose,omitempty"`
}

type DogfoodComposeBlock struct {
	Regenerate *DogfoodRegenerateBlock `toml:"regenerate" json:"regenerate,omitempty"`
}

type DogfoodRegenerateBlock struct {
	Paths   []string `toml:"paths" json:"paths"`
	Command string   `toml:"command" json:"command"`
}

func (c *IrisToml) ComposeRegeneration() *DogfoodRegenerateBlock {
	if c == nil || c.Dogfood == nil || c.Dogfood.Compose == nil {
		return nil
	}
	return c.Dogfood.Compose.Regenerate
}

func (b *DogfoodRegenerateBlock) Validate() []ValidationError {
	if b == nil {
		return nil
	}
	const field = "dogfood.compose.regenerate."
	var errs []ValidationError
	if strings.TrimSpace(b.Command) == "" || strings.ContainsRune(b.Command, 0) {
		errs = append(errs, ValidationError{Field: field + "command", Message: "expected a nonblank shell command"})
	}
	if len(b.Paths) == 0 {
		errs = append(errs, ValidationError{Field: field + "paths", Message: "expected at least one generated file path"})
	}
	seen := make(map[string]bool, len(b.Paths))
	for _, p := range b.Paths {
		if !validGeneratedPath(p) {
			errs = append(errs, ValidationError{Field: field + "paths", Message: fmt.Sprintf("%q must be an exact repository-relative file path", p)})
		} else if seen[p] {
			errs = append(errs, ValidationError{Field: field + "paths", Message: fmt.Sprintf("duplicate path %q", p)})
		}
		seen[p] = true
	}
	return errs
}

func validGeneratedPath(p string) bool {
	if p == "." || !fs.ValidPath(p) || strings.ContainsAny(p, "\\\x00") {
		return false
	}
	for _, part := range strings.Split(p, "/") {
		if strings.EqualFold(part, ".git") {
			return false
		}
	}
	return true
}
