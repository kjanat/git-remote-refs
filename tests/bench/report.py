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


def summarize(out):
    groups = defaultdict(dict)
    for line in (out / "samples.jsonl").read_text().splitlines():
        row = json.loads(line)
        group = groups[row["target"], row["kind"]]
        group[row["rev"], row["i"]] = row
    lines = [
        f"Base {row['base']} → head {row['head']}",
        "",
        "Live Git HTTP. RSS and linear memory are MiB. Wasm input compares buffer → stream on head.",
        "",
        "| Target | Workload | Pairs | Metric | Base → head | Paired change (ms only) |",
        "| --- | --- | ---: | --- | ---: | --- |",
    ]
    for (target, kind), samples in groups.items():
        labels = ("buffer", "stream") if target == "wasm-input" else ("base", "head")
        count = len(samples) // 2
        if len(samples) % 2:
            raise ValueError("unpaired sample")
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
