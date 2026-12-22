"""Populate a bare repository. Git writes every object and serves every packet."""

import subprocess as sp
from pathlib import Path


def git(*args, data=b""):
    return sp.check_output(["git", "-C", "repo.git", *args], input=data).strip()


sp.check_call(["git", "init", "-q", "--bare", "--object-format=sha1", "repo.git"])
blob = git("hash-object", "-w", "--stdin", data=b"benchmark\n")
ids = []
for i in range(8):
    entries = b"".join(
        b"100644 blob " + blob + f"\tfile-{i}-{j:05d}\n".encode() for j in range(10000)
    )
    ids.append(git("mktree", data=entries))
Path("ids").write_bytes(b"\n".join(ids) + b"\n")
git(
    "update-ref",
    "--stdin",
    data=b"".join(
        f"create refs/tags/v{i} ".encode() + ids[i % len(ids)] + b"\n"
        for i in range(50000)
    ),
)
git("pack-refs", "--all", "--prune")
