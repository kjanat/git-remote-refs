import json
import tempfile
import unittest
from pathlib import Path

from report import summarize


class ReportTest(unittest.TestCase):
    def test_incomplete_or_mixed_runs_do_not_publish(self):
        shas = {"base": "a", "head": "b"}
        sample = dict(**shas, target="rust", kind="refs", i=0, ms=1)
        a, b = [dict(sample, rev=rev) for rev in shas]
        for rows in ([], [a], [a, b, a], [a, dict(b, head="c")], [a, dict(b, i=1)]):
            with self.subTest(rows=rows), tempfile.TemporaryDirectory() as tmp:
                out = Path(tmp)
                (out / "samples.jsonl").write_text(
                    "".join(json.dumps(r) + "\n" for r in rows)
                )
                with self.assertRaises(ValueError):
                    summarize(out, {("rust", "refs"): 1}, shas)
                self.assertFalse((out / "summary.md").exists())
