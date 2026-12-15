"""Guard services that must stay opt-in.

``time-window-resumer`` runs a CLI subcommand that ships with the source
release. On an install whose langgraph image predates the subcommand the
service exits 2, ``restart: unless-stopped`` restarts it forever, and the
restart loop burns a full core (measured 101% CPU, 457 restarts). The
service must therefore stay out of the default profile set and only run
when its profile is explicitly enabled.
"""

from __future__ import annotations

from pathlib import Path

import yaml

REPO_ROOT = Path(__file__).resolve().parents[1]
COMPOSE = REPO_ROOT / "docker-compose.yml"


def test_time_window_resumer_is_opt_in() -> None:
    services = yaml.safe_load(COMPOSE.read_text())
    resumer = services["services"]["time-window-resumer"]
    assert resumer.get("profiles") == ["time-window"], (
        "time-window-resumer must stay behind the 'time-window' profile: without it the "
        "service starts on every install and restart-loops when the image lacks the "
        "time-window-resume subcommand"
    )