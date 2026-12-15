package compose

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/BitterSecurity/Decepticon/clients/launcher/internal/runtime"
)

// TestBaseArgs_PodmanComposeStandalone pins the Docker-free argv: the
// standalone podman-compose provider is the compose binary itself, so no
// leading "compose" subcommand is emitted.
func TestBaseArgs_PodmanComposeStandalone(t *testing.T) {
	t.Setenv("DECEPTICON_STACK_NAME", "")
	c := &Compose{
		Home:        "/test",
		ComposeFile: "/test/docker-compose.yml",
		EnvFile:     "/test/.env",
		Runtime: runtime.Runtime{
			Name:        "podman",
			Bin:         "/usr/bin/podman-compose",
			ComposeArgs: []string{},
			EngineBin:   "/usr/bin/podman",
		},
	}
	args := c.baseArgs()
	want := []string{
		"-p", "decepticon",
		"-f", "/test/docker-compose.yml",
		"--env-file", "/test/.env",
	}
	if !slices.Equal(args, want) {
		t.Fatalf("baseArgs() = %v, want %v", args, want)
	}
}

// TestComposeEnv_ExportsContainerSocketForPodman verifies the CLI's
// /var/run/docker.sock mount resolves to the rootless Podman API socket
// instead of a path that does not exist on a Docker-free host.
func TestComposeEnv_ExportsContainerSocketForPodman(t *testing.T) {
	sock := "/run/user/1000/podman/podman.sock"
	c := &Compose{
		Home:    t.TempDir(),
		Runtime: runtime.Runtime{Name: "podman", DockerHost: "unix://" + sock},
	}
	env := c.composeEnv()
	if !containsKV(env, "DECEPTICON_CONTAINER_SOCKET", sock) {
		t.Errorf("composeEnv() missing DECEPTICON_CONTAINER_SOCKET=%s: %v", sock, env)
	}
	if !containsKV(env, "DOCKER_HOST", "unix://"+sock) {
		t.Errorf("composeEnv() missing DOCKER_HOST for nested Docker-API clients: %v", env)
	}
}

func TestComposeEnv_ExportsNullSocketWhenPodmanSocketMissing(t *testing.T) {
	c := &Compose{
		Home:    t.TempDir(),
		Runtime: runtime.Runtime{Name: "podman"},
	}
	env := c.composeEnv()
	if !containsKV(env, "DECEPTICON_CONTAINER_SOCKET", "/dev/null") {
		t.Errorf("composeEnv() should fall back to /dev/null without a Podman socket: %v", env)
	}
}

func TestComposeEnv_ExportsDockerSocketDefault(t *testing.T) {
	c := &Compose{
		Home:    t.TempDir(),
		Runtime: runtime.Runtime{Name: "docker", Bin: "docker", ComposeArgs: []string{"compose"}, EngineBin: "docker"},
	}
	env := c.composeEnv()
	if !containsKV(env, "DECEPTICON_CONTAINER_SOCKET", "/var/run/docker.sock") {
		t.Errorf("composeEnv() = %v, want DECEPTICON_CONTAINER_SOCKET=/var/run/docker.sock", env)
	}
}

// TestUpArgs_PodmanOmitsWait pins the Podman hang fix: podman-compose's --wait
// waits for `running` on healthcheck-less services, and this stack ships
// one-shot services that exit immediately, so passing it blocks until the
// timeout. The launcher's own readiness wait covers those services instead.
func TestUpArgs_PodmanOmitsWait(t *testing.T) {
	c := &Compose{Runtime: runtime.Runtime{Name: "podman", Bin: "podman-compose", ComposeArgs: []string{}}}
	args := c.upArgs("cli", "openshell")
	want := []string{
		"--profile", "cli", "--profile", "openshell",
		"up", "-d", "--no-build",
	}
	if !slices.Equal(args, want) {
		t.Fatalf("podman upArgs() = %v, want %v (no --wait)", args, want)
	}
}

func TestUpArgs_DockerKeepsWait(t *testing.T) {
	c := &Compose{Runtime: runtime.Runtime{Name: "docker", Bin: "docker", ComposeArgs: []string{"compose"}}}
	args := c.upArgs("cli")
	want := []string{
		"--profile", "cli",
		"up", "-d", "--no-build",
		"--wait", "--wait-timeout", startupTimeoutSeconds(),
	}
	if !slices.Equal(args, want) {
		t.Fatalf("docker upArgs() = %v, want %v", args, want)
	}
}

// TestCliEnvVersion_OmitsLocalOnlyDevTag pins the run-env rule: compose applies
// `run -e` values to image interpolation, and "dev" is a local-only tag, so
// injecting it makes every service resolve :dev (pull → manifest unknown, then
// a build attempt against Dockerfiles a release install does not ship).
func TestCliEnvVersion_OmitsLocalOnlyDevTag(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"dev", ""},
		{"vdev", ""},
		{"1.6.0", "1.6.0"},
		{"v1.6.0", "v1.6.0"},
		{"", ""},
	} {
		if got := CliEnvVersion(tc.in); got != tc.want {
			t.Errorf("CliEnvVersion(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// TestComposeEnv_VersionPin pins the .version → image tag rule: a release
// version is pinned, the local-only "dev" tag is not (it would resolve every
// service to :dev on an install running published images).
func TestComposeEnv_VersionPin(t *testing.T) {
	c := &Compose{
		Home:        t.TempDir(),
		ComposeFile: "/test/docker-compose.yml",
		EnvFile:     "/test/.env",
		Runtime:     runtime.Runtime{Name: "docker", Bin: "docker", ComposeArgs: []string{"compose"}},
	}
	versionFile := filepath.Join(c.Home, ".version")

	if err := os.WriteFile(versionFile, []byte("dev\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if containsKV(c.composeEnv(), "DECEPTICON_VERSION", "dev") {
		t.Error("composeEnv() must not pin the local-only dev tag")
	}

	if err := os.WriteFile(versionFile, []byte("1.6.0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !containsKV(c.composeEnv(), "DECEPTICON_VERSION", "1.6.0") {
		t.Error("composeEnv() must pin a released version tag")
	}
}

func containsKV(env []string, key, value string) bool {
	want := key + "=" + value
	for _, kv := range env {
		if kv == want {
			return true
		}
	}
	return false
}
