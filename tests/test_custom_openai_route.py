"""A documented CUSTOM_OPENAI_* trio must register its proxy route.

``custom/<model>`` is the only model the custom endpoint serves (all tiers
collapse to it), but the proxy's ``model_list`` was seeded solely from
``DECEPTICON_MODEL*`` env vars. ``decepticon onboard`` writes only the
``CUSTOM_OPENAI_*`` trio, so a fresh install answered every request with
``400 Invalid model name ... model=custom/<model>`` until the operator
added an undocumented ``DECEPTICON_MODEL`` line by hand.
"""

from __future__ import annotations

import os
import sys
from pathlib import Path

REPO_ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(REPO_ROOT / "config"))

import litellm_dynamic_config  # noqa: E402


def _routes(monkeypatch, **extra: str) -> dict[str, dict]:
    for name in ("CUSTOM_OPENAI_API_BASE", "CUSTOM_OPENAI_API_KEY", "CUSTOM_OPENAI_MODEL"):
        monkeypatch.delenv(name, raising=False)
        monkeypatch.delenv("DECEPTICON_MODEL", raising=False)
    for name, value in extra.items():
        monkeypatch.setenv(name, value)
    merged = litellm_dynamic_config.merge_dynamic_models({}, os.environ)
    return {entry["model_name"]: entry for entry in merged["model_list"]}


def test_custom_trio_registers_route(monkeypatch) -> None:
    routes = _routes(
        monkeypatch,
        CUSTOM_OPENAI_API_BASE="https://gateway.example/v1",
        CUSTOM_OPENAI_API_KEY="k" * 32,
        CUSTOM_OPENAI_MODEL="deepseek-v4.1-flash:free",
    )
    entry = routes["custom/deepseek-v4.1-flash:free"]
    params = entry["litellm_params"]
    assert params["model"] == "openai/deepseek-v4.1-flash:free"
    assert params["api_base"] == "os.environ/CUSTOM_OPENAI_API_BASE"
    assert params["api_key"] == "os.environ/CUSTOM_OPENAI_API_KEY"


def test_custom_route_needs_base_and_model(monkeypatch) -> None:
    routes = _routes(
        monkeypatch,
        CUSTOM_OPENAI_API_KEY="k" * 32,
        CUSTOM_OPENAI_MODEL="deepseek-v4.1-flash:free",
    )
    assert "custom/deepseek-v4.1-flash:free" not in routes