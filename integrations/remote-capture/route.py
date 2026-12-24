"""Smart-denylist router for VitaCore remote Codex and Antigravity capture."""
import json
import os
import sys
from pathlib import Path

home = Path.home()

DENIED_SYSTEM_ROOTS = (
    "/tmp",
    "/private/tmp",
    "/var",
    "/private/var",
    "/etc",
    "/private/etc",
    "/System",
    "/Library",
    "/Applications",
    "/usr",
    "/bin",
    "/sbin",
    "/dev",
    "/cores",
    "/opt",
)

DENIED_HOME_RELS = (
    ".ssh",
    ".gnupg",
    ".aws",
    ".kube",
    ".docker",
    ".password-store",
    ".config/pavo",
    ".config/vitacore-mobile",
    "Library",
    ".Trash",
)

DENIED_COMPONENTS = frozenset({".git", "qq-cat-sandbox"})


def _is_under(path: str, base: str) -> bool:
    return path == base or path.startswith(base + "/")


def is_denied_path(path, home_dir=home) -> bool:
    p = os.path.normpath(str(path))
    if not p.startswith("/") or p in ("/", "."):
        return True
    for root in DENIED_SYSTEM_ROOTS:
        if _is_under(p, root):
            return True
    h = Path(home_dir)
    h_resolved = os.path.normpath(str(h.resolve())) if h.exists() else os.path.normpath(str(h))
    h_raw = os.path.normpath(str(h))
    for base_home in {h_raw, h_resolved}:
        for rel in DENIED_HOME_RELS:
            if _is_under(p, os.path.join(base_home, rel)):
                return True
    parts = p.split("/")
    return any(part in DENIED_COMPONENTS for part in parts)


def resolve_pavo_bin(home_dir=home) -> str:
    env_bin = os.environ.get("PAVO_BIN")
    if env_bin and os.path.isfile(env_bin) and os.access(env_bin, os.X_OK):
        return env_bin
    h = Path(home_dir)
    repo_bin = Path(__file__).resolve().parents[2] / "bin" / "pavo"
    for candidate in (h / ".local/bin/pavo", h / ".local/bin/pavo-mac", repo_bin):
        if candidate.is_file() and os.access(candidate, os.X_OK):
            return str(candidate)
    return "pavo"


def config(cwd):
    if not isinstance(cwd, str) or not cwd:
        return None
    p = Path(cwd)
    if not p.is_absolute() or not p.is_dir():
        return None
    try:
        actual = p.resolve(strict=True)
    except OSError:
        return None
    if is_denied_path(actual):
        return None
    return os.environ.get("PAVO_REMOTE_CONFIG") or "capture.json"


def command(cfg):
    cfg_path = Path(cfg)
    if not cfg_path.is_absolute():
        cfg_path = home / ".config/pavo" / cfg_path
    return [
        resolve_pavo_bin(),
        "hook",
        "codex",
        "--remote-config",
        str(cfg_path),
    ]


if __name__ == "__main__":
    import subprocess

    data = sys.stdin.buffer.read()
    try:
        cwd = json.loads(data).get("cwd")
    except (ValueError, AttributeError):
        cwd = None
    cfg = config(cwd)
    if cfg:
        sys.exit(subprocess.run(command(cfg), input=data).returncode)
    print("{}")
