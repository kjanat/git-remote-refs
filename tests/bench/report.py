import json
from collections import defaultdict
from math import comb
from statistics import median


def paired(a, b):
    changes = sorted(100 * (y / x - 1) for x, y in zip(a, b, strict=True))
    n = len(changes)
    # Invert the two-sided sign test for a distribution-free median interval.
    tail = 0
    for i in range(n):
        tail += comb(n, i)
        if 2 * tail > 0.05 * 2**n:
            break
    delta = f"{median(changes):+.1f}%"
    if i:
        delta += f" [{changes[i - 1]:+.1f}, {changes[-i]:+.1f}]"
    return delta


def summarize(out, expected, shas):
    groups = defaultdict(dict)
    for line in (out / "samples.jsonl").read_text().splitlines():
        row = json.loads(line)
        group = groups[row["target"], row["kind"]]
        key = row["rev"], row["i"]
        if key in group:
            raise ValueError(f"duplicate sample {key}")
        if any(row[k] != sha for k, sha in shas.items()):
            raise ValueError("inconsistent revisions")
        group[key] = row
    if groups.keys() != expected.keys():
        raise ValueError("unexpected or incomplete workload matrix")
    lines = [
        f"Base {shas['base']} → head {shas['head']}",
        "",
        "Live Git HTTP. RSS and linear memory are MiB. Wasm input compares buffer → stream on head.",
        "",
        "| Target | Workload | Pairs | Metric | Base → head | Paired change (ms only) |",
        "| --- | --- | ---: | --- | ---: | --- |",
    ]
    for (target, kind), samples in groups.items():
        labels = ("buffer", "stream") if target == "wasm-input" else ("base", "head")
        count = expected[target, kind]
        if samples.keys() != {(r, i) for r in labels for i in range(count)}:
            raise ValueError(f"unexpected or incomplete samples for {target} {kind}")
        for key in ("ms", "rss", "linear", "bytes", "allocs"):
            if key not in samples[labels[0], 0]:
                continue
            a, b = ([samples[r, i][key] for i in range(count)] for r in labels)
            delta = paired(a, b) if key == "ms" else ""
            lines.append(
                f"| {target} | {kind} | {count} | {key} | {median(a):.2f} → {median(b):.2f} | {delta} |"
            )
    text = "\n".join(lines) + "\n"
    (out / "summary.md").write_text(text)
    print(text, out / "summary.md")
