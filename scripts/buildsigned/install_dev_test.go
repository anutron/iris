package buildsigned

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/anutron/iris/internal/config"
)

func TestSelfReloadBuildInstallsCLI(t *testing.T) {
	doc, validation, err := config.LoadIrisToml("../../.iris.toml", true)
	if err != nil || len(validation) != 0 {
		t.Fatalf("load self-reload config: %v %v", err, validation)
	}
	repo := t.TempDir()
	for _, file := range []string{"Makefile", "scripts/build-signed.sh"} {
		body, err := os.ReadFile(filepath.Join("../..", file))
		if err != nil {
			t.Fatal(err)
		}
		dest := filepath.Join(repo, file)
		if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
			t.Fatal(err)
		}
		write(t, dest, string(body))
	}
	builder := filepath.Join(repo, "build-fixture")
	write(t, builder, "#!/bin/sh\nprintf 'new iris\n' > \"$1\"\nchmod +x \"$1\"\n")
	home := filepath.Join(t.TempDir(), "Iris operator")
	cli := filepath.Join(home, "bin", "iris")
	run := func(path string) ([]byte, error) {
		cmd := exec.Command(doc.Build.Command[0], doc.Build.Command[1:]...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "HOME="+home, "PATH="+path, "IRIS_SKIP_SIGN=1", "IRIS_BUILD_CMD="+builder)
		return cmd.CombinedOutput()
	}

	path := os.Getenv("PATH")
	if out, err := run(path); err != nil {
		t.Fatalf("install: %v\n%s", err, out)
	}
	if info, err := os.Stat(cli); err != nil || info.Mode().Perm()&0o111 == 0 {
		t.Fatalf("CLI missing or not executable: %v, %v", info, err)
	}
	for _, binary := range []string{cli, filepath.Join(repo, "bin", "iris")} {
		if body, err := os.ReadFile(binary); err != nil || string(body) != "new iris\n" {
			t.Fatalf("%s: got %q, %v", binary, body, err)
		}
	}

	fakebin := t.TempDir()
	write(t, filepath.Join(fakebin, "cp"), "#!/bin/sh\nprintf partial > \"$3\"\nexit 10\n")
	if out, err := run(fakebin + string(os.PathListSeparator) + path); err == nil {
		t.Fatalf("failed copy reported success:\n%s", out)
	}
	if body, err := os.ReadFile(cli); err != nil || string(body) != "new iris\n" {
		t.Fatalf("failed copy changed installed CLI: %q, %v", body, err)
	}
	if left, err := filepath.Glob(filepath.Join(home, "bin", ".iris-install.*")); err != nil || len(left) != 0 {
		t.Fatalf("copy left temporary files: %v, %v", left, err)
	}
}
