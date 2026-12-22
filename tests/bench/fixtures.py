import subprocess as sp
from pathlib import Path


def git(*args, data=b""):
    return sp.check_output(["git", "-C", "repo.git", *args], input=data)


def pkt(data):
    return b"%04x" % (len(data) + 4) + data


sp.check_call(["git", "init", "-q", "--bare", "--object-format=sha1", "repo.git"])
Path("v2").write_bytes(
    b"".join(pkt(l) for l in [b"version 2\n", b"ls-refs\n", b"fetch=shallow\n"])
    + b"0000"
)
with open("refs", "wb") as f:
    f.writelines(pkt(f"{i + 1:040x} refs/tags/v{i}\n".encode()) for i in range(50000))
    f.write(b"0000")
ids = []
for i in range(8):
    data = b"".join(
        f"100644 file-{i}-{j:05d}\0".encode() + bytes([j % 255 + 1]) * 20
        for j in range(10000)
    )
    ids.append(git("hash-object", "-w", "-t", "tree", "--stdin", data=data))
Path("ids").write_bytes(b"".join(ids))
pack = git("pack-objects", "--stdout", data=b"".join(ids))
Path("trees").write_bytes(
    pkt(b"packfile\n")
    + b"".join(pkt(b"\1" + pack[i : i + 65515]) for i in range(0, len(pack), 65515))
    + b"0000"
)
