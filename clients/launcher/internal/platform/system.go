package platform

import (
	"context"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/BitterSecurity/Decepticon/clients/launcher/internal/config"
	containerruntime "github.com/BitterSecurity/Decepticon/clients/launcher/internal/runtime"
)

// osReleasePath is overridable in tests. The default reads the
// freedesktop.org /etc/os-release file present on every modern Linux
// distribution (Debian, Kali, Arch, BlackArch, Parrot, Raspberry Pi OS).
var osReleasePath = "/etc/os-release"

// detectRuntime probes the container runtime. Overridable in tests so the
// host's real runtime state does not make the suite non-deterministic.
var detectRuntime = containerruntime.Detect

// composeProbe reports whether the detected compose provider answers.
// Overridable in tests for the same reason.
var composeProbe = composeProviderAvailable

// SystemInfo is a one-shot snapshot of the host environment. `decepticon
// onboard` renders it so the user can confirm — before configuring any
// credentials — that the machine they are on can actually run the container
// stack, on whichever OS/architecture they happen to be using.
type SystemInfo struct {
	OS               string // GOOS: "windows", "darwin", "linux"
	Arch             string // GOARCH: "amd64", "arm64", ...
	Distro           string // Linux distro pretty-name; "" off Linux
	IsWSL            bool   // running inside Windows Subsystem for Linux
	RuntimeName      string // "docker", "podman", or "nerdctl"; "" when none
	RuntimeVersion   string // engine version, for diagnostics
	RuntimeInstalled bool   // a supported runtime binary is on PATH and responds
	RuntimeRunning   bool   // the engine answers `<bin> info`
	ComposeAvailable bool   // a Compose v2-compatible provider works
	Rootless         bool   // Podman/Docker is running rootless
}

// LinuxDistro returns the human-readable distribution name from
// /etc/os-release (PRETTY_NAME), e.g. "Kali GNU/Linux Rolling" or
// "Debian GNU/Linux 12 (bookworm)". Returns "" on non-Linux hosts or
// when the file cannot be read/parsed.
func LinuxDistro() string {
	if runtime.GOOS != "linux" {
		return ""
	}
	data, err := os.ReadFile(osReleasePath)
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "PRETTY_NAME="); ok {
			return strings.Trim(v, `"`)
		}
	}
	return ""
}

// Detect probes the host environment once through the shared runtime
// detector. A missing binary or stopped engine degrades to false flags
// rather than an error, so onboarding can still configure credentials.
func Detect() SystemInfo {
	si := SystemInfo{
		OS:     runtime.GOOS,
		Arch:   runtime.GOARCH,
		Distro: LinuxDistro(),
		IsWSL:  IsWSL(),
	}
	config.ApplyContainerRuntimeOverride()
	rt, err := detectRuntime()
	if err != nil {
		return si
	}
	si.RuntimeName = rt.Name
	si.RuntimeVersion = rt.Version
	si.RuntimeInstalled = true
	// Detect only returns after `<bin> info` succeeds.
	si.RuntimeRunning = true
	si.Rootless = rt.Rootless
	si.ComposeAvailable = composeProbe(rt)
	return si
}

func composeProviderAvailable(rt containerruntime.Runtime) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	bin, prefix := rt.ComposeCommand()
	args := append(append([]string{}, prefix...), "version")
	return exec.CommandContext(ctx, bin, args...).Run() == nil
}

// OSLabel returns a friendly OS name for display.
func (si SystemInfo) OSLabel() string {
	switch si.OS {
	case "windows":
		return "Windows"
	case "darwin":
		return "macOS"
	case "linux":
		if si.Distro != "" {
			return si.Distro
		}
		return "Linux"
	default:
		return si.OS
	}
}

// RuntimeLabel renders the detected runtime for the onboarding summary.
func (si SystemInfo) RuntimeLabel() string {
	if si.RuntimeName == "" {
		return "not found"
	}
	label := si.RuntimeName
	if si.RuntimeVersion != "" {
		label += " " + si.RuntimeVersion
	}
	if si.Rootless {
		label += " · rootless"
	}
	if si.ComposeAvailable {
		label += " · compose"
	}
	return label
}

// Ready reports whether the host can run the Decepticon stack right now
// (runtime installed and responsive, Compose provider present).
func (si SystemInfo) Ready() bool {
	return si.RuntimeInstalled && si.RuntimeRunning && si.ComposeAvailable
}

// RuntimeHint returns OS- and engine-appropriate remediation text when
// the stack cannot start, or "" when everything is ready.
func (si SystemInfo) RuntimeHint() string {
	if !si.RuntimeInstalled {
		switch si.OS {
		case "windows":
			return "No container runtime found — install Docker Desktop: https://docs.docker.com/desktop/install/windows-install/ or Podman Desktop: https://podman-desktop.io/"
		case "darwin":
			return "No container runtime found — install Docker Desktop: https://docs.docker.com/desktop/install/mac-install/ or Podman Desktop: https://podman-desktop.io/"
		default:
			return "No container runtime found — install Podman with podman-compose: https://podman.io/docs/installation, or Docker Engine with Compose v2: https://docs.docker.com/engine/install/"
		}
	}
	if !si.RuntimeRunning {
		switch si.RuntimeName {
		case "podman":
			return "Podman is installed but not responding — run `podman info` to diagnose, and ensure cgroups v2 is enabled."
		case "docker":
			if si.OS == "linux" && !si.IsWSL {
				return "Docker is installed but the daemon is not running — start it with: sudo systemctl start docker"
			}
			return "Docker is installed but not running — start Docker Desktop, then re-run onboarding."
		default:
			return si.RuntimeName + " is installed but not responding — run `" + si.RuntimeName + " info` to diagnose."
		}
	}
	if !si.ComposeAvailable {
		switch si.RuntimeName {
		case "podman":
			return "podman-compose is missing — install https://github.com/containers/podman-compose (recommended; no Docker tooling required) or configure a Podman compose provider."
		case "docker":
			return "Docker Compose v2 is missing — install the compose plugin: https://docs.docker.com/compose/install/"
		default:
			return si.RuntimeName + " has no Compose v2-compatible provider — install one and retry onboarding."
		}
	}
	return ""
}
