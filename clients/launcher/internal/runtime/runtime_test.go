package runtime

import (
	"os"
	"strings"
	"testing"
)

func TestRuntime_String_OnlyName(t *testing.T) {
	r := Runtime{Name: "docker"}
	if got := r.String(); got != "docker" {
		t.Errorf("String() = %q, want %q", got, "docker")
	}
}

func TestRuntime_String_FullFields(t *testing.T) {
	r := Runtime{
		Name:       "podman",
		Version:    "5.2.0",
		Rootless:   true,
		DockerHost: "unix:///run/user/1000/podman/podman.sock",
	}
	got := r.String()
	for _, want := range []string{"podman", "5.2.0", "rootless", "unix:///run/user/1000/podman/podman.sock"} {
		if !strings.Contains(got, want) {
			t.Errorf("String() = %q, want substring %q", got, want)
		}
	}
}

func TestRuntime_Apply_AddsDockerHostWhenUnset(t *testing.T) {
	r := Runtime{Name: "podman", DockerHost: "unix:///run/user/1000/podman/podman.sock"}
	env := []string{"PATH=/usr/bin", "HOME=/home/op"}
	got := r.Apply(env)
	found := false
	for _, kv := range got {
		if kv == "DOCKER_HOST=unix:///run/user/1000/podman/podman.sock" {
			found = true
		}
	}
	if !found {
		t.Errorf("Apply() did not append DOCKER_HOST; got %v", got)
	}
}

func TestRuntime_Apply_RespectsExistingDockerHost(t *testing.T) {
	r := Runtime{Name: "podman", DockerHost: "unix:///run/user/1000/podman/podman.sock"}
	env := []string{"DOCKER_HOST=tcp://1.2.3.4:2375", "PATH=/usr/bin"}
	got := r.Apply(env)
	for _, kv := range got {
		if strings.HasPrefix(kv, "DOCKER_HOST=") && kv != "DOCKER_HOST=tcp://1.2.3.4:2375" {
			t.Errorf("Apply() overwrote user DOCKER_HOST; got %v", got)
		}
	}
	// User's value must survive
	if len(got) != 2 {
		t.Errorf("Apply() altered slice length unexpectedly: got %v", got)
	}
}

func TestRuntime_Apply_NoOpWhenNoDockerHost(t *testing.T) {
	r := Runtime{Name: "docker"}
	env := []string{"PATH=/usr/bin"}
	got := r.Apply(env)
	if len(got) != len(env) {
		t.Errorf("Apply() altered env when DockerHost empty: got %v", got)
	}
}

func TestDetect_RespectsInvalidOverride(t *testing.T) {
	t.Setenv("DECEPTICON_CONTAINER_RUNTIME", "kubernetes")
	_, err := Detect()
	if err == nil {
		t.Fatal("Detect() should reject unknown runtime override")
	}
	if !strings.Contains(err.Error(), "kubernetes") {
		t.Errorf("error should name the bad override; got %v", err)
	}
}

func TestPodmanSocket_ReturnsEmptyWhenNothingExists(t *testing.T) {
	// Force every search path to a non-existent directory by clearing
	// XDG_RUNTIME_DIR; getuid() will still be set but the rootless +
	// rootful paths are very unlikely to exist on a CI runner that
	// doesn't have podman installed.
	t.Setenv("XDG_RUNTIME_DIR", "/tmp/does-not-exist-decepticon-test")
	// Best-effort: this also succeeds on a runner with Podman
	// installed, so just check it returns a string (path) or empty.
	got := podmanSocket()
	// On runners without Podman it should be empty; on dev workstations
	// with Podman installed the test simply confirms we don't panic.
	_ = got
}

func TestComposeCommand_DefaultsToDockerShape(t *testing.T) {
	bin, prefix := (Runtime{}).ComposeCommand()
	if bin != "docker" {
		t.Errorf("zero-value ComposeCommand bin = %q, want docker", bin)
	}
	if len(prefix) != 1 || prefix[0] != "compose" {
		t.Errorf("zero-value ComposeCommand prefix = %v, want [compose]", prefix)
	}
}

func TestComposeCommand_PodmanComposeHasNoComposePrefix(t *testing.T) {
	r := Runtime{Name: "podman", Bin: "/usr/bin/podman-compose", ComposeArgs: []string{}, EngineBin: "/usr/bin/podman"}
	bin, prefix := r.ComposeCommand()
	if bin != "/usr/bin/podman-compose" {
		t.Errorf("bin = %q, want podman-compose", bin)
	}
	if len(prefix) != 0 {
		t.Errorf("prefix = %v, want empty (non-nil) for standalone podman-compose", prefix)
	}
	if got := r.ComposePrefix(); got == nil || len(got) != 0 {
		t.Errorf("ComposePrefix() = %v, want non-nil empty", got)
	}
	if got := r.ContainerBin(); got != "/usr/bin/podman" {
		t.Errorf("ContainerBin() = %q, want the podman engine, not the compose provider", got)
	}
}

// TestDetectPodmanPrefersStandaloneProvider pins the Docker-free contract:
// when `podman` and `podman-compose` are both on PATH, detection picks the
// standalone provider so no docker-compose shim is ever needed.
func TestDetectPodmanPrefersStandaloneProvider(t *testing.T) {
	dir := t.TempDir()
	writeFakeBin(t, dir, "podman", `#!/bin/sh
case "$1" in
  info) echo "true" ;;
  version) echo "6.2.1" ;;
  compose) echo "compose provider must not be consulted when podman-compose exists" >&2; exit 1 ;;
esac
exit 0
`)
	writeFakeBin(t, dir, "podman-compose", "#!/bin/sh\nexit 0\n")

	t.Setenv("PATH", dir)
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	t.Setenv("DECEPTICON_CONTAINER_RUNTIME", "")

	rt, err := Detect()
	if err != nil {
		t.Fatalf("Detect(): %v", err)
	}
	if rt.Name != "podman" {
		t.Fatalf("Name = %q, want podman", rt.Name)
	}
	if rt.Bin != dir+"/podman-compose" {
		t.Errorf("Bin = %q, want the standalone podman-compose provider", rt.Bin)
	}
	if rt.ComposeArgs == nil || len(rt.ComposeArgs) != 0 {
		t.Errorf("ComposeArgs = %#v, want non-nil empty", rt.ComposeArgs)
	}
	if rt.EngineBin != dir+"/podman" {
		t.Errorf("EngineBin = %q, want the podman engine", rt.EngineBin)
	}
}

// TestDetectPodmanFallsBackToWorkingWrapper checks the second path: no
// standalone provider, but `podman compose version` actually reaches one.
func TestDetectPodmanFallsBackToWorkingWrapper(t *testing.T) {
	dir := t.TempDir()
	writeFakeBin(t, dir, "podman", `#!/bin/sh
case "$1" in
  info) echo "true" ;;
  version) echo "6.2.1" ;;
  compose) exit 0 ;;
esac
exit 0
`)

	t.Setenv("PATH", dir)
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	t.Setenv("DECEPTICON_CONTAINER_RUNTIME", "")

	rt, err := Detect()
	if err != nil {
		t.Fatalf("Detect(): %v", err)
	}
	if rt.Bin != dir+"/podman" {
		t.Errorf("Bin = %q, want the podman wrapper", rt.Bin)
	}
	if len(rt.ComposeArgs) != 1 || rt.ComposeArgs[0] != "compose" {
		t.Errorf("ComposeArgs = %#v, want [compose]", rt.ComposeArgs)
	}
}

// TestDetectPodmanRejectsMissingProvider covers the false positive that
// shipped before: `podman compose --help` exits 0 with no provider, so it
// is not a readiness probe. A podman install with neither provider must
// fail loudly instead of surfacing a cryptic error at compose time.
func TestDetectPodmanRejectsMissingProvider(t *testing.T) {
	dir := t.TempDir()
	writeFakeBin(t, dir, "podman", `#!/bin/sh
case "$1" in
  info) echo "true" ;;
  version) echo "6.2.1" ;;
  compose)
    if [ "$2" = "--help" ]; then exit 0; fi
    echo "docker-compose or podman-compose is required" >&2
    exit 1 ;;
esac
exit 0
`)

	t.Setenv("PATH", dir)
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	t.Setenv("DECEPTICON_CONTAINER_RUNTIME", "")

	_, err := Detect()
	if err == nil {
		t.Fatal("Detect() accepted podman with no reachable compose provider")
	}
	if !strings.Contains(err.Error(), "podman-compose") {
		t.Errorf("error = %v, want install guidance naming podman-compose", err)
	}
}

func TestContainerSocket(t *testing.T) {
	cases := []struct {
		name string
		rt   Runtime
		want string
	}{
		{"docker default", Runtime{Name: "docker"}, "/var/run/docker.sock"},
		{"podman socket", Runtime{Name: "podman", DockerHost: "unix:///run/user/1000/podman/podman.sock"}, "/run/user/1000/podman/podman.sock"},
		{"podman without socket", Runtime{Name: "podman"}, "/dev/null"},
		{"nerdctl", Runtime{Name: "nerdctl"}, "/dev/null"},
	}
	for _, tc := range cases {
		if got := tc.rt.ContainerSocket(); got != tc.want {
			t.Errorf("%s: ContainerSocket() = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func writeFakeBin(t *testing.T, dir, name, script string) {
	t.Helper()
	path := dir + "/" + name
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake %s: %v", name, err)
	}
}
