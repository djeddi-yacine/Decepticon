package platform

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	containerruntime "github.com/BitterSecurity/Decepticon/clients/launcher/internal/runtime"
)

func TestLinuxDistroParsesPrettyName(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("LinuxDistro only reads /etc/os-release on Linux")
	}
	dir := t.TempDir()
	f := filepath.Join(dir, "os-release")
	content := "NAME=\"Kali GNU/Linux\"\nPRETTY_NAME=\"Kali GNU/Linux Rolling\"\nID=kali\n"
	if err := os.WriteFile(f, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	orig := osReleasePath
	osReleasePath = f
	defer func() { osReleasePath = orig }()

	if got := LinuxDistro(); got != "Kali GNU/Linux Rolling" {
		t.Fatalf("LinuxDistro() = %q, want %q", got, "Kali GNU/Linux Rolling")
	}
}

func TestLinuxDistroMissingFile(t *testing.T) {
	orig := osReleasePath
	osReleasePath = filepath.Join(t.TempDir(), "does-not-exist")
	defer func() { osReleasePath = orig }()

	if got := LinuxDistro(); got != "" {
		t.Fatalf("LinuxDistro() = %q, want empty string", got)
	}
}

func TestDetectReportsPodmanWithoutDocker(t *testing.T) {
	origDetect, origCompose := detectRuntime, composeProbe
	defer func() { detectRuntime, composeProbe = origDetect, origCompose }()

	// A Podman-only host: no docker binary anywhere, podman-compose works.
	detectRuntime = func() (containerruntime.Runtime, error) {
		return containerruntime.Runtime{
			Name:        "podman",
			Bin:         "/usr/bin/podman-compose",
			ComposeArgs: []string{},
			EngineBin:   "/usr/bin/podman",
			Version:     "6.2.1",
			Rootless:    true,
		}, nil
	}
	composeProbe = func(containerruntime.Runtime) bool { return true }

	si := Detect()
	if si.OS != runtime.GOOS || si.Arch != runtime.GOARCH {
		t.Fatalf("Detect() OS/Arch = %s/%s, want %s/%s", si.OS, si.Arch, runtime.GOOS, runtime.GOARCH)
	}
	if si.RuntimeName != "podman" || si.RuntimeVersion != "6.2.1" {
		t.Fatalf("Detect() runtime = %q/%q, want podman/6.2.1", si.RuntimeName, si.RuntimeVersion)
	}
	if !si.Ready() {
		t.Error("Ready() = false for a Podman host with a working compose provider")
	}
	if si.RuntimeHint() != "" {
		t.Errorf("RuntimeHint() = %q, want empty for a ready host", si.RuntimeHint())
	}
	if got := si.RuntimeLabel(); !contains(got, "podman 6.2.1") || !contains(got, "rootless") || !contains(got, "compose") {
		t.Errorf("RuntimeLabel() = %q, want name, version, rootless and compose", got)
	}
}

func TestDetectWithoutRuntime(t *testing.T) {
	origDetect, origCompose := detectRuntime, composeProbe
	defer func() { detectRuntime, composeProbe = origDetect, origCompose }()

	detectRuntime = func() (containerruntime.Runtime, error) {
		return containerruntime.Runtime{}, errors.New("no supported container runtime found")
	}
	composeProbe = func(containerruntime.Runtime) bool {
		t.Fatal("compose must not be probed without a runtime")
		return false
	}

	si := Detect()
	if si.RuntimeInstalled || si.RuntimeRunning || si.ComposeAvailable || si.Ready() {
		t.Fatalf("Detect() = %#v, want all runtime flags false", si)
	}
	if si.RuntimeHint() == "" {
		t.Fatal("RuntimeHint() should explain how to install a runtime")
	}
	if si.RuntimeLabel() != "not found" {
		t.Errorf("RuntimeLabel() = %q, want %q", si.RuntimeLabel(), "not found")
	}
}

func TestOSLabel(t *testing.T) {
	cases := map[string]SystemInfo{
		"Windows":                {OS: "windows"},
		"macOS":                  {OS: "darwin"},
		"Linux":                  {OS: "linux"},
		"Kali GNU/Linux Rolling": {OS: "linux", Distro: "Kali GNU/Linux Rolling"},
	}
	for want, si := range cases {
		if got := si.OSLabel(); got != want {
			t.Errorf("OSLabel() = %q, want %q", got, want)
		}
	}
}

// TestRuntimeHint_ComposeMissing exercises the Compose-provider-missing
// branch — the engine itself is running but the compose command fails.
// Common on RHEL/CentOS where a separate compose package is required.
func TestRuntimeHint_ComposeMissing(t *testing.T) {
	si := SystemInfo{
		OS:               "linux",
		RuntimeName:      "docker",
		RuntimeInstalled: true,
		RuntimeRunning:   true,
		ComposeAvailable: false,
	}
	if si.Ready() {
		t.Error("Ready() should be false when Compose is missing")
	}
	hint := si.RuntimeHint()
	if hint == "" {
		t.Fatal("RuntimeHint() should return non-empty when Compose is missing")
	}
	if !contains(hint, "Compose v2") {
		t.Errorf("RuntimeHint() = %q, want mention of 'Compose v2'", hint)
	}
}

// TestRuntimeHint_PodmanComposeMissing points a Podman user at
// podman-compose rather than Docker tooling.
func TestRuntimeHint_PodmanComposeMissing(t *testing.T) {
	si := SystemInfo{
		OS:               "linux",
		RuntimeName:      "podman",
		RuntimeInstalled: true,
		RuntimeRunning:   true,
		ComposeAvailable: false,
	}
	hint := si.RuntimeHint()
	if !contains(hint, "podman-compose") {
		t.Errorf("RuntimeHint() = %q, want mention of podman-compose", hint)
	}
	if contains(hint, "Docker Compose v2 is missing") {
		t.Errorf("RuntimeHint() = %q, must not demand Docker tooling from a Podman host", hint)
	}
}

// TestRuntimeHint_LinuxDaemonStopped covers the Linux-non-WSL branch
// that points the user at `systemctl start docker` instead of Docker
// Desktop. Without this case, the launcher would show the macOS / WSL
// "Start Docker Desktop" hint to a Kali / Debian / Arch user — wrong UX.
func TestRuntimeHint_LinuxDaemonStopped(t *testing.T) {
	si := SystemInfo{
		OS:               "linux",
		RuntimeName:      "docker",
		RuntimeInstalled: true,
		RuntimeRunning:   false,
		IsWSL:            false,
	}
	hint := si.RuntimeHint()
	if !contains(hint, "systemctl start docker") {
		t.Errorf("RuntimeHint() = %q, want mention of `systemctl start docker` for native Linux", hint)
	}
}

// TestRuntimeHint_WSLDaemonStopped covers the WSL-on-Windows branch
// where the right remediation is "Start Docker Desktop on Windows",
// not `systemctl` (which won't work — WSL2 typically doesn't run
// systemd, and Docker Desktop integration is the supported path).
func TestRuntimeHint_WSLDaemonStopped(t *testing.T) {
	si := SystemInfo{
		OS:               "linux",
		RuntimeName:      "docker",
		RuntimeInstalled: true,
		RuntimeRunning:   false,
		IsWSL:            true,
	}
	hint := si.RuntimeHint()
	if contains(hint, "systemctl start docker") {
		t.Errorf("RuntimeHint() = %q, must NOT suggest systemctl when running under WSL", hint)
	}
	if !contains(hint, "Docker Desktop") {
		t.Errorf("RuntimeHint() = %q, want mention of 'Docker Desktop' for WSL host", hint)
	}
}

// TestRuntimeHint_PodmanStopped points at `podman info`, not Docker.
func TestRuntimeHint_PodmanStopped(t *testing.T) {
	si := SystemInfo{OS: "linux", RuntimeName: "podman", RuntimeInstalled: true, RuntimeRunning: false}
	hint := si.RuntimeHint()
	if !contains(hint, "podman info") {
		t.Errorf("RuntimeHint() = %q, want mention of `podman info`", hint)
	}
	if contains(hint, "Docker Desktop") || contains(hint, "systemctl start docker") {
		t.Errorf("RuntimeHint() = %q, must not offer Docker remediation for Podman", hint)
	}
}

// TestRuntimeHint_PerOSInstallURL verifies the install URL points at the
// correct vendor docs per OS. A Windows user being told to install
// Docker Engine (Linux package) is a UX failure that wastes ~10
// minutes of operator time on first run.
func TestRuntimeHint_PerOSInstallURL(t *testing.T) {
	cases := []struct {
		os       string
		wantPart string
	}{
		{"windows", "windows-install"},
		{"darwin", "mac-install"},
		{"linux", "podman.io/docs/installation"},
	}
	for _, c := range cases {
		hint := SystemInfo{OS: c.os}.RuntimeHint()
		if !contains(hint, c.wantPart) {
			t.Errorf("OS=%s: RuntimeHint() = %q, want substring %q", c.os, hint, c.wantPart)
		}
	}
}

// TestDetect_ComposeProbeOnlyRunsWithRuntime checks that the compose
// probe is gated on a runtime being present; a missing runtime must not
// trigger a stray compose invocation.
func TestDetect_ComposeProbeOnlyRunsWithRuntime(t *testing.T) {
	origDetect, origCompose := detectRuntime, composeProbe
	defer func() { detectRuntime, composeProbe = origDetect, origCompose }()

	probed := false
	detectRuntime = func() (containerruntime.Runtime, error) {
		return containerruntime.Runtime{Name: "docker", Bin: "docker", ComposeArgs: []string{"compose"}, EngineBin: "docker"}, nil
	}
	composeProbe = func(containerruntime.Runtime) bool { probed = true; return true }

	si := Detect()
	if !probed {
		t.Fatal("compose provider was not probed for a detected runtime")
	}
	if !si.ComposeAvailable {
		t.Error("ComposeAvailable should be true when the probe succeeds")
	}
}

// TestLinuxDistroIgnoresQuotedValues exercises the unquoting logic so
// distros that don't quote PRETTY_NAME (Arch, some Debian rolling
// builds) parse correctly.
func TestLinuxDistroIgnoresQuotedValues(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("LinuxDistro only reads /etc/os-release on Linux")
	}
	dir := t.TempDir()
	f := filepath.Join(dir, "os-release")
	content := "PRETTY_NAME=Arch Linux\nID=arch\n"
	if err := os.WriteFile(f, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	orig := osReleasePath
	osReleasePath = f
	defer func() { osReleasePath = orig }()

	if got := LinuxDistro(); got != "Arch Linux" {
		t.Errorf("LinuxDistro() = %q, want %q (unquoted PRETTY_NAME)", got, "Arch Linux")
	}
}

// contains wraps strings.Contains as a tiny test helper. Kept named
// the same as Go's builtin map check to read naturally in assertions.
func contains(haystack, needle string) bool {
	return strings.Contains(haystack, needle)
}
