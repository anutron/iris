package secrets

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/anutron/iris/internal/config"
)

// Covers export-op-bootstrap-to-hooks's secrets-resolution delta: "Op
// bootstrap export to project subprocesses". Every test here resolves the
// bootstrap through env:// or a faked keychain runner, never a real
// `security` or `op` binary.

const bootstrapTestTarget = "IRIS_TEST_OP_SA_TOKEN"

func bootstrapBlock(source string) config.SecretsBlock {
	return config.SecretsBlock{Op: config.OpSecretConfig{
		BootstrapSource: source,
		BootstrapTarget: bootstrapTestTarget,
	}}
}

func TestBootstrapEnv_ExportsResolvedCredential(t *testing.T) {
	resetMemo(t)
	t.Setenv("IRIS_TEST_BOOTSTRAP_SRC", "sa-token-value")

	got := BootstrapEnv(context.Background(), bootstrapBlock("env://IRIS_TEST_BOOTSTRAP_SRC"), nil)
	want := []string{bootstrapTestTarget + "=sa-token-value"}
	if !slices.Equal(got, want) {
		t.Fatalf("BootstrapEnv = %v, want %v", got, want)
	}
}

func TestBootstrapEnv_ViaKeychainUsesSeamNotRealBinary(t *testing.T) {
	resetMemo(t)
	var calls []string
	swapSubprocessRunner(t, func(_ context.Context, name string, args []string, _ []string, _ time.Duration) (string, bool) {
		calls = append(calls, name+" "+strings.Join(args, " "))
		if name != "security" {
			t.Fatalf("unexpected subprocess %q", name)
		}
		return "kc-token", true
	})

	sc := bootstrapBlock("keychain://op-sa/thanx")
	for i := 0; i < 2; i++ {
		got := BootstrapEnv(context.Background(), sc, nil)
		if !slices.Equal(got, []string{bootstrapTestTarget + "=kc-token"}) {
			t.Fatalf("call %d: BootstrapEnv = %v", i, got)
		}
	}
	if len(calls) != 1 {
		t.Fatalf("expected one memoized keychain lookup, got %d: %v", len(calls), calls)
	}
}

func TestBootstrapEnv_UnconfiguredExportsNothingAndResolvesNothing(t *testing.T) {
	resetMemo(t)
	swapSubprocessRunner(t, func(_ context.Context, name string, _ []string, _ []string, _ time.Duration) (string, bool) {
		t.Fatalf("unconfigured bootstrap must not invoke %q", name)
		return "", false
	})
	t.Setenv("IRIS_TEST_BOOTSTRAP_SRC", "sa-token-value")

	cases := map[string]config.SecretsBlock{
		"absent":      {},
		"source only": {Op: config.OpSecretConfig{BootstrapSource: "env://IRIS_TEST_BOOTSTRAP_SRC"}},
		"target only": {Op: config.OpSecretConfig{BootstrapTarget: bootstrapTestTarget}},
	}
	for name, sc := range cases {
		buf := captureLogs(t)
		if got := BootstrapEnv(context.Background(), sc, nil); len(got) != 0 {
			t.Fatalf("%s: BootstrapEnv = %v, want empty", name, got)
		}
		if buf.Len() != 0 {
			t.Fatalf("%s: unconfigured bootstrap must be silent, got log: %s", name, buf.String())
		}
	}
}

func TestBootstrapEnv_FailedResolveLeavesUnsetAndWarns(t *testing.T) {
	resetMemo(t)
	os.Unsetenv("IRIS_TEST_BOOTSTRAP_MISSING")
	buf := captureLogs(t)

	got := BootstrapEnv(context.Background(), bootstrapBlock("env://IRIS_TEST_BOOTSTRAP_MISSING"), nil)
	if len(got) != 0 {
		t.Fatalf("BootstrapEnv = %v, want empty on failed resolve", got)
	}
	logged := buf.String()
	if !strings.Contains(logged, bootstrapTestTarget) || !strings.Contains(logged, "env://IRIS_TEST_BOOTSTRAP_MISSING") {
		t.Fatalf("expected warning naming target and source, got log: %s", logged)
	}
}

func TestBootstrapEnv_BlankResolvedValueIsAFailure(t *testing.T) {
	resetMemo(t)
	t.Setenv("IRIS_TEST_BOOTSTRAP_BLANK", "   ")
	if got := BootstrapEnv(context.Background(), bootstrapBlock("env://IRIS_TEST_BOOTSTRAP_BLANK"), nil); len(got) != 0 {
		t.Fatalf("BootstrapEnv = %v, want empty for a blank credential", got)
	}
}

func TestBootstrapEnv_ExplicitTargetWins(t *testing.T) {
	resetMemo(t)
	swapSubprocessRunner(t, func(_ context.Context, name string, _ []string, _ []string, _ time.Duration) (string, bool) {
		t.Fatalf("an explicit target must short-circuit before resolving (%q)", name)
		return "", false
	})
	sc := bootstrapBlock("keychain://op-sa")
	got := BootstrapEnv(context.Background(), sc, map[string]string{bootstrapTestTarget: "explicit"})
	if len(got) != 0 {
		t.Fatalf("BootstrapEnv = %v, want empty when the target is set explicitly", got)
	}
}

func TestBootstrapEnv_NeverLogsValueNorSetsOwnEnv(t *testing.T) {
	resetMemo(t)
	const secret = "sa-token-never-logged-9d1e"
	t.Setenv("IRIS_TEST_BOOTSTRAP_SRC", secret)
	os.Unsetenv(bootstrapTestTarget)
	buf := captureLogs(t)

	got := BootstrapEnv(context.Background(), bootstrapBlock("env://IRIS_TEST_BOOTSTRAP_SRC"), nil)
	if len(got) != 1 {
		t.Fatalf("BootstrapEnv = %v, want one entry", got)
	}
	if strings.Contains(buf.String(), secret) {
		t.Fatalf("credential leaked into logs: %s", buf.String())
	}
	if _, set := os.LookupEnv(bootstrapTestTarget); set {
		t.Fatalf("BootstrapEnv must never set %s on iris's own process", bootstrapTestTarget)
	}
}

func TestResolveEnv_IncludesBootstrapExport(t *testing.T) {
	resetMemo(t)
	t.Setenv("IRIS_TEST_BOOTSTRAP_SRC", "sa-token-value")
	t.Setenv("IRIS_TEST_OTHER_SRC", "other-value")

	sc := bootstrapBlock("env://IRIS_TEST_BOOTSTRAP_SRC")
	sc.Env = map[string]string{"OTHER": "env://IRIS_TEST_OTHER_SRC"}
	got := ResolveEnv(context.Background(), sc)
	slices.Sort(got)
	want := []string{bootstrapTestTarget + "=sa-token-value", "OTHER=other-value"}
	if !slices.Equal(got, want) {
		t.Fatalf("ResolveEnv = %v, want %v", got, want)
	}
}

func TestResolveEnv_SecretsEnvMappingForTargetWinsOverBootstrap(t *testing.T) {
	resetMemo(t)
	t.Setenv("IRIS_TEST_BOOTSTRAP_SRC", "sa-token-value")
	t.Setenv("IRIS_TEST_EXPLICIT_SRC", "explicit-value")

	sc := bootstrapBlock("env://IRIS_TEST_BOOTSTRAP_SRC")
	sc.Env = map[string]string{bootstrapTestTarget: "env://IRIS_TEST_EXPLICIT_SRC"}
	got := ResolveEnv(context.Background(), sc)
	want := []string{bootstrapTestTarget + "=explicit-value"}
	if !slices.Equal(got, want) {
		t.Fatalf("ResolveEnv = %v, want %v", got, want)
	}
}

func TestResolveEnvPreserving_ExplicitKeySkipsBootstrapOnly(t *testing.T) {
	resetMemo(t)
	t.Setenv("IRIS_TEST_BOOTSTRAP_SRC", "sa-token-value")
	t.Setenv("IRIS_TEST_OTHER_SRC", "other-value")

	sc := bootstrapBlock("env://IRIS_TEST_BOOTSTRAP_SRC")
	sc.Env = map[string]string{"OTHER": "env://IRIS_TEST_OTHER_SRC"}
	got := ResolveEnvPreserving(context.Background(), sc, map[string]string{bootstrapTestTarget: "from-build-env"})
	want := []string{"OTHER=other-value"}
	if !slices.Equal(got, want) {
		t.Fatalf("ResolveEnvPreserving = %v, want %v", got, want)
	}
}

// An op:// bootstrap source is invalid (validate rejects it), but unvalidated
// peeks still reach the resolver. It must fail cleanly instead of recursing
// until the stack overflows and kills the daemon.
func TestBootstrapEnv_OpSchemeBootstrapFailsWithoutRecursing(t *testing.T) {
	resetMemo(t)
	swapSubprocessRunner(t, func(_ context.Context, name string, _ []string, _ []string, _ time.Duration) (string, bool) {
		t.Fatalf("an op:// bootstrap must never invoke %q", name)
		return "", false
	})
	buf := captureLogs(t)
	sc := bootstrapBlock("op://Private/sa/token")
	sc.Env = map[string]string{"OTHER": "op://vault/item/field"}

	if got := BootstrapEnv(context.Background(), sc, nil); len(got) != 0 {
		t.Fatalf("BootstrapEnv = %v, want empty", got)
	}
	if got := ResolveEnv(context.Background(), sc); len(got) != 0 {
		t.Fatalf("ResolveEnv = %v, want empty", got)
	}
	if !strings.Contains(buf.String(), bootstrapTestTarget) {
		t.Fatalf("expected a warning naming the target, got log: %s", buf.String())
	}
}

// A [secrets.env] mapping for the bootstrap target is the explicit value, so
// BootstrapEnv (used by hooks that don't get [secrets.env]) exports it too.
func TestBootstrapEnv_SecretsEnvMappingForTargetIsExported(t *testing.T) {
	resetMemo(t)
	t.Setenv("IRIS_TEST_BOOTSTRAP_SRC", "sa-token-value")
	t.Setenv("IRIS_TEST_EXPLICIT_SRC", "explicit-value")

	sc := bootstrapBlock("env://IRIS_TEST_BOOTSTRAP_SRC")
	sc.Env = map[string]string{bootstrapTestTarget: "env://IRIS_TEST_EXPLICIT_SRC"}
	got := BootstrapEnv(context.Background(), sc, nil)
	if !slices.Equal(got, []string{bootstrapTestTarget + "=explicit-value"}) {
		t.Fatalf("BootstrapEnv = %v, want the [secrets.env] mapping's value", got)
	}
}
