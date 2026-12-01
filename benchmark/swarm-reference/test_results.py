import json
from pathlib import Path
import tempfile
import unittest

from run import summarize, compact, sample_lines, invalidate
from compare import compare


class ResultsTest(unittest.TestCase):
    def peer(self, index, seconds=1):
        return {"peer_index": index, "completion_seconds": seconds, "error": ""}

    def test_expected_ids_and_duplicates(self):
        seed = self.peer(0)
        for rows in ([seed, self.peer(1)], [seed, self.peer(1), self.peer(1)],
                     [seed, {"peer_index": 1, "error": "crashed"}, self.peer(2)]):
            r = summarize(rows, 2)
            self.assertFalse(r["valid"])
            self.assertEqual(len(r["peers"]), 3)
            self.assertIsNone(r["t100_seconds"])
        r = summarize([self.peer(3)], 2)
        self.assertFalse(r["valid"])
        self.assertEqual(len(r["unexpected_records"]), 1)

    def test_complete_distribution(self):
        r = summarize([self.peer(i, i) for i in range(5)], 4)
        self.assertTrue(r["valid"])
        self.assertEqual((r["p25_seconds"], r["p50_seconds"], r["p75_seconds"], r["t100_seconds"]), (1,2,3,4))
        self.assertEqual(r["gini"], .25)
        self.assertEqual(r["success"], 4)

    def test_compaction_preserves_observations(self):
        with tempfile.TemporaryDirectory() as root:
            path = Path(root)
            (path/"peer-1.samples").write_text('{"pieces":[1]}\n')
            compact(path)
            self.assertFalse((path/"peer-1.samples").exists())
            self.assertEqual(sample_lines(path,1), ['{"pieces":[1]}'])

    def test_runtime_error_invalidates_complete_times(self):
        result = summarize([self.peer(0), self.peer(1)], 1)
        invalidate(result, "worker exited unexpectedly")
        self.assertFalse(result["valid"])
        self.assertEqual(result["success"], 1)
        self.assertIsNone(result["t100_seconds"])

    def test_comparison_rejects_conditions_and_failures(self):
        with tempfile.TemporaryDirectory() as root:
            dirs = [Path(root)/n for n in ("a", "b")]
            for d in dirs:
                d.mkdir()
                (d/"manifest.json").write_text(json.dumps({"scenario_id":"same", "scenario":{"size":1}, "treatment":{}}))
                (d/"result.json").write_text(json.dumps(summarize([self.peer(0),self.peer(1)],1)))
            self.assertEqual(compare(*dirs)["ratios_right_over_left"]["t100_seconds"], 1)
            (dirs[1]/"manifest.json").write_text(json.dumps({"scenario_id":"other", "scenario":{"size":2}}))
            with self.assertRaises(ValueError):
                compare(*dirs)
            (dirs[1]/"manifest.json").write_text((dirs[0]/"manifest.json").read_text())
            (dirs[1]/"result.json").write_text(json.dumps(summarize([],1)))
            with self.assertRaises(ValueError):
                compare(*dirs)


if __name__ == "__main__":
    unittest.main()
