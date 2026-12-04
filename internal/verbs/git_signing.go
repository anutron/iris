package verbs

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"

	"github.com/anutron/iris/internal/config"
	"github.com/anutron/iris/internal/hostexec"
	"github.com/anutron/iris/internal/secrets"
)

var errAgentSigning = errors.New("Argus agent signing failed")

// hostCommitEnv returns an override only for commit-capable steps in agent-key
// mode. Load it before changing the checkout so a setup failure has no cleanup.
func hostCommitEnv(ctx context.Context, taskID, step string, canCommit bool) ([]string, error) {
	if !canCommit {
		return nil, nil
	}
	env, err := argusSigningEnv(ctx, taskID)
	if err != nil {
		return nil, fmt.Errorf("%s: %w: %w", step, errAgentSigning, err)
	}
	return env, nil
}

func argusSigningEnv(ctx context.Context, taskID string) ([]string, error) {
	ref, resolver, err := config.LoadArgusSigning()
	if err != nil || ref == "" {
		return nil, err
	}
	helper := hostexec.CommandContext(ctx, nil, "argus")
	if helper.Err != nil {
		return nil, fmt.Errorf("locate the Argus signing helper on the host PATH: %w", helper.Err)
	}

	const serviceAccount = "OP_SERVICE_ACCOUNT_TOKEN"
	if strings.TrimSpace(os.Getenv(serviceAccount)) != "" {
		resolver.Op = config.OpSecretConfig{BootstrapSource: "env://" + serviceAccount, BootstrapTarget: serviceAccount}
	}
	bootstrap := resolver.Op.BootstrapSource
	if resolver.Op.BootstrapTarget != serviceAccount ||
		(!strings.HasPrefix(bootstrap, "keychain://") && !strings.HasPrefix(bootstrap, "env://")) {
		return nil, fmt.Errorf("configure an Argus 1Password service-account bootstrap for the agent public key")
	}
	publicKey, ok := secrets.ResolveUncached(ctx, resolver, ref)
	keyType, _, _ := strings.Cut(publicKey, " ")
	if !ok || strings.ContainsAny(publicKey, "\x00\r\n") ||
		(!strings.HasPrefix(keyType, "ssh-") && !strings.HasPrefix(keyType, "ecdsa-") && !strings.HasPrefix(keyType, "sk-")) {
		return nil, fmt.Errorf("could not resolve the SSH public key for git.agent_signing_key; run argus doctor")
	}

	entries := [][2]string{
		{"commit.gpgsign", "true"},
		{"gpg.format", "ssh"},
		{"user.signingkey", "key::" + publicKey},
		{"gpg.ssh.program", helper.Path},
	}
	n := 0
	if count := os.Getenv("GIT_CONFIG_COUNT"); count != "" {
		n, err = strconv.Atoi(count)
		if err != nil || n < 0 || n > math.MaxInt-len(entries) {
			return nil, fmt.Errorf("invalid GIT_CONFIG_COUNT")
		}
	}

	env := append(os.Environ(), "GIT_CONFIG_COUNT="+strconv.Itoa(n+len(entries)))
	parameters := os.Getenv("GIT_CONFIG_PARAMETERS")
	for i, kv := range entries {
		index := strconv.Itoa(n + i)
		env = append(env, "GIT_CONFIG_KEY_"+index+"="+kv[0], "GIT_CONFIG_VALUE_"+index+"="+kv[1])
		// Git gives GIT_CONFIG_PARAMETERS precedence over GIT_CONFIG_COUNT.
		if parameters != "" {
			parameters += " '" + strings.ReplaceAll(kv[0]+"="+kv[1], "'", `'\''`) + "'"
		}
	}
	if parameters != "" {
		env = append(env, "GIT_CONFIG_PARAMETERS="+parameters)
	}
	return append(env,
		"ARGUS_TASK_ID="+taskID,
		"ARGUS_GIT_SIGN_CONFIG_ERROR=",
		"ARGUS_GIT_SIGN_URL=",
		"ARGUS_GIT_SIGN_TOKEN=",
		// The replay step distinguishes Git's signing error from conflicts.
		"LC_ALL=C",
	), nil
}
