"""Retry pending remote capture queues for all configured ~/.config/pavo/*.json files."""
import subprocess
import sys
from pathlib import Path

BASE = Path(__file__).resolve().parent
if str(BASE) not in sys.path:
    sys.path.insert(0, str(BASE))

from route import command, home


def discover_configs(config_dir=None, args=None):
    if args:
        return list(args)
    base = Path(config_dir) if config_dir is not None else home / ".config/pavo"
    if not base.is_dir():
        return []
    names = sorted(p.name for p in base.glob("*.json") if p.is_file())
    if "capture.json" in names:
        names.remove("capture.json")
        names.insert(0, "capture.json")
    return names


def main(argv=None):
    configs = discover_configs(args=sys.argv[1:] if argv is None else argv)
    rc = 0
    for cfg in configs:
        rc |= subprocess.run(command(cfg) + ["--retry"], timeout=35).returncode
    return rc


if __name__ == "__main__":
    sys.exit(main())
