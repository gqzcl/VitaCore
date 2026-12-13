"""Pair one local QQ adapter with the gateway running as the same OS user."""

import argparse
from getpass import getpass
import hashlib
import os
from pathlib import Path
import re
import secrets


def bind_owner(folder, peer):
    path = folder / "owner.binding"
    digest = hashlib.sha256(("vita.qq.owner.v1\0" + peer).encode()).hexdigest()
    try:
        fd = os.open(path, os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600)
    except FileExistsError:
        if not secrets.compare_digest(path.read_text().strip(), digest):
            raise ValueError("此 VitaCore 已绑定另一位主人，不能共用个人记忆")
    else:
        with os.fdopen(fd, "w") as stream:
            stream.write(digest + "\n")


def pair(client, account, peer):
    if client not in {"aurabot", "hakimipara"}:
        raise ValueError("未知插件")
    if account == peer or not all(re.fullmatch(r"[1-9][0-9]{4,19}", n) for n in (account, peer)):
        raise ValueError("请输入两个不同的 QQ 号")
    folder = Path.home() / ".config" / "vitacore-masks"
    folder.mkdir(mode=0o700, parents=True, exist_ok=True)
    if folder.is_symlink() or folder.stat().st_uid != os.getuid():
        raise PermissionError("配对目录所有者异常")
    folder.chmod(0o700)
    key = folder / (client + ".key")
    pin = folder / (client + ".binding")
    if key.exists() or pin.exists():
        token = key.read_text().strip()
        expected = hashlib.sha256("\0".join((client, token, account, peer)).encode()).hexdigest()
        if len(token) < 32 or not secrets.compare_digest(pin.read_text().strip(), expected):
            raise ValueError("已有配对与输入不匹配")
        bind_owner(folder, peer)
        return
    bind_owner(folder, peer)
    token = secrets.token_hex(32)
    digest = hashlib.sha256("\0".join((client, token, account, peer)).encode()).hexdigest()
    created = []
    try:
        for path, value in ((pin, digest), (key, token)):
            with os.fdopen(os.open(path, os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600), "w") as stream:
                created.append(path)
                stream.write(value + "\n")
    except BaseException:
        for path in created:
            path.unlink(missing_ok=True)
        raise


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("client", choices=("aurabot", "hakimipara"))
    args = parser.parse_args()
    pair(args.client, getpass("机器人 QQ 号: ").strip(), getpass("主人 QQ 号: ").strip())
    print("已完成本机配对，采集开关由假面管理页控制。")
