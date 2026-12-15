package infracontrol

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestComposeCommandEnv_AppendsRuntimeVars pins the merge contract: the
// runtime-derived env lands LAST so a fresh detection wins over any stale
// value the process inherited (exec.Cmd keeps the last entry per key).
func TestComposeCommandEnv_AppendsRuntimeVars(t *testing.T) {
	orig := runtimeComposeEnvFn
	runtimeComposeEnvFn = func() []string {
		return []string{
			"DECEPTICON_CONTAINER_SOCKET=/run/user/1000/podman/podman.sock",
			"OPENSHELL_COMPUTE_SOCK=/run/user/1000/podman/podman.sock",
		}
	}
	t.Cleanup(func() { runtimeComposeEnvFn = orig })

	env := ComposeCommandEnv()
	last := map[string]string{}
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok {
			last[k] = v
		}
	}
	if got := last["DECEPTICON_CONTAINER_SOCKET"]; got != "/run/user/1000/podman/podman.sock" {
		t.Errorf("DECEPTICON_CONTAINER_SOCKET = %q, want the runtime-derived value to win", got)
	}
	if got := last["OPENSHELL_COMPUTE_SOCK"]; got != "/run/user/1000/podman/podman.sock" {
		t.Errorf("OPENSHELL_COMPUTE_SOCK = %q, want the runtime-derived value to win", got)
	}
}

// TestDefaultRuntimeComposeEnv_PodmanHost exercises the real derivation on a
// stubbed Podman-only host: the daemon must interpolate the rootless Podman
// socket and the keep-id gateway layout, not the Docker defaults.
func TestDefaultRuntimeComposeEnv_PodmanHost(t *testing.T) {
	binDir := t.TempDir()
	writeStubBin(t, binDir, "podman", `#!/bin/sh
case "$1" in
  info) echo "true" ;;
  version) echo "6.2.1" ;;
  compose) echo "provider must not be consulted when podman-compose exists" >&2; exit 1 ;;
esac
exit 0
`)
	writeStubBin(t, binDir, "podman-compose", "#!/bin/sh\nexit 0\n")

	t.Setenv("PATH", binDir)
	t.Setenv("DECEPTICON_CONTAINER_RUNTIME", "")

	xdg := t.TempDir()
	sock := filepath.Join(xdg, "podman", "podman.sock")
	if err := os.MkdirAll(filepath.Dir(sock), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sock, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_RUNTIME_DIR", xdg)

	home := t.TempDir()
	t.Setenv("DECEPTICON_HOME", home)

	env := defaultRuntimeComposeEnv()
	got := map[string]string{}
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok {
			got[k] = v
		}
	}
	if got["DECEPTICON_CONTAINER_SOCKET"] != sock {
		t.Errorf("DECEPTICON_CONTAINER_SOCKET = %q, want %q", got["DECEPTICON_CONTAINER_SOCKET"], sock)
	}
	if got["OPENSHELL_COMPUTE_SOCK"] != sock {
		t.Errorf("OPENSHELL_COMPUTE_SOCK = %q, want %q", got["OPENSHELL_COMPUTE_SOCK"], sock)
	}
	if want := filepath.Join(home, "openshell"); got["OPENSHELL_DATA_DIR"] != want {
		t.Errorf("OPENSHELL_DATA_DIR = %q, want %q", got["OPENSHELL_DATA_DIR"], want)
	}
	if want := filepath.Join(home, "openshell-gateway.toml"); got["OPENSHELL_GATEWAY_TOML"] != want {
		t.Errorf("OPENSHELL_GATEWAY_TOML = %q, want %q", got["OPENSHELL_GATEWAY_TOML"], want)
	}
	if got["OPENSHELL_GATEWAY_USERNS"] != "keep-id" {
		t.Errorf("OPENSHELL_GATEWAY_USERNS = %q, want keep-id", got["OPENSHELL_GATEWAY_USERNS"])
	}
}

// TestDefaultRuntimeComposeEnv_NoRuntime keeps the pre-Podman fallback: with
// no usable container runtime, compose falls back to the in-file Docker
// defaults instead of failing.
func TestDefaultRuntimeComposeEnv_NoRuntime(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	t.Setenv("DECEPTICON_CONTAINER_RUNTIME", "")
	if env := defaultRuntimeComposeEnv(); env != nil {
		t.Errorf("defaultRuntimeComposeEnv() = %v, want nil without a container runtime", env)
	}
}

func writeStubBin(t *testing.T, dir, name, script string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
}
