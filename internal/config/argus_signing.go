package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"
)

// LoadArgusSigning reads Argus's host policy and returns the public key field
// reference for agent-key mode. An empty reference preserves host Git config.
func LoadArgusSigning() (string, SecretsBlock, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", SecretsBlock{}, fmt.Errorf("locate the Argus config: %w", err)
	}
	data, err := os.ReadFile(filepath.Join(home, ".argus", "config.toml"))
	if errors.Is(err, os.ErrNotExist) {
		return "", SecretsBlock{}, nil
	}
	if err != nil {
		return "", SecretsBlock{}, fmt.Errorf("read the Argus config: %w", err)
	}

	var doc struct {
		Git struct {
			Policy string `toml:"agent_commit_signing"`
			Key    string `toml:"agent_signing_key"`
		} `toml:"git"`
		Secrets struct {
			Op OpSecretConfig `toml:"op"`
		} `toml:"secrets"`
	}
	if err := toml.Unmarshal(data, &doc); err != nil {
		// TOML diagnostics can contain config values.
		return "", SecretsBlock{}, fmt.Errorf("parse ~/.argus/config.toml; run argus doctor")
	}
	switch doc.Git.Policy {
	case "", "inherit", "unsigned":
		return "", SecretsBlock{}, nil
	case "agent-key":
		key := strings.TrimSpace(doc.Git.Key)
		if !strings.HasPrefix(key, "op://") || key == "op://" || strings.ContainsAny(key, "\x00\r\n") {
			return "", SecretsBlock{}, fmt.Errorf("git.agent_signing_key must reference a 1Password SSH key item")
		}
		return key + "/public key", SecretsBlock{Op: doc.Secrets.Op}, nil
	default:
		return "", SecretsBlock{}, fmt.Errorf("invalid git.agent_commit_signing in ~/.argus/config.toml; run argus doctor")
	}
}
