import json
from pathlib import Path
import tempfile
import unittest
from types import SimpleNamespace
from unittest.mock import patch

from run import summarize, compact, sample_lines, invalidate, lt_worker, write_fixture_payload
from compare import compare, median_ratios
from summarize import summarize as summarize_archive
from analyze import analyze, startup_metrics
from series import main as run_series


class ResultsTest(unittest.TestCase):
    def test_fixture_payload_is_deterministic_and_piece_distinct(self):
        with tempfile.TemporaryDirectory() as root:
            first, second = Path(root)/"first", Path(root)/"second"
            self.assertEqual(write_fixture_payload(first, 35, 8), 5)
            self.assertEqual(write_fixture_payload(second, 35, 8), 5)
            self.assertEqual(first.read_bytes(), second.read_bytes())
            pieces = [first.read_bytes()[i:i+8] for i in range(0, 35, 8)]
            self.assertEqual(len(pieces), len(set(pieces)))

    def test_reference_explicitly_retains_completed_connections(self):
        settings = {}
        def capture(values):
            settings.update(values)
            raise RuntimeError("settings captured")
        config = {"control": ".", "index": 0, "port": 43100, "upload_bps": 1,
                  "download_bps": 0, "slots": 16, "connections": 30}
        with patch.dict("sys.modules", {"libtorrent": SimpleNamespace(session=capture)}), \
             patch("run.read_json", return_value=config), \
             self.assertRaisesRegex(RuntimeError, "settings captured"):
            lt_worker(Path("unused"))
        self.assertFalse(settings["close_redundant_connections"])

    def test_reference_can_drop_completed_connections(self):
        settings = {}
        def capture(values):
            settings.update(values)
            raise RuntimeError("settings captured")
        config = {"control": ".", "index": 0, "port": 43100, "upload_bps": 1,
                  "download_bps": 0, "slots": 16, "connections": 30,
                  "drop_mutually_complete_peers": True}
        with patch.dict("sys.modules", {"libtorrent": SimpleNamespace(session=capture)}), \
             patch("run.read_json", return_value=config), \
             self.assertRaisesRegex(RuntimeError, "settings captured"):
            lt_worker(Path("unused"))
        self.assertTrue(settings["close_redundant_connections"])

    def peer(self, index, seconds=1):
        return {"peer_index": index, "completion_seconds": seconds, "error": ""}

    def test_startup_observations_keep_missing_peers_in_denominator(self):
        metrics = startup_metrics([[], [
            {"elapsed_seconds": 2, "pieces": [0]},
            {"elapsed_seconds": 4, "pieces": [0,1,2,3], "uploaded_bytes": 16},
        ], [
            {"elapsed_seconds": 3, "pieces": [0], "uploaded_bytes": 16},
            {"elapsed_seconds": 9, "pieces": [0,1,2,3]},
        ]], cutoff=5)
        self.assertEqual(metrics["first_verified_piece"]["p50_seconds"], 2)
        self.assertEqual(metrics["first_observed_payload_upload"]["p90_seconds"], 4)
        self.assertEqual(metrics["four_verified_pieces"]["expected"], 2)
        self.assertEqual(metrics["four_verified_pieces"]["observed"], 1)
        self.assertIsNone(metrics["four_verified_pieces"]["p50_seconds"])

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

    def test_incomplete_series_has_no_performance_claim(self):
        with tempfile.TemporaryDirectory() as root:
            path = Path(root)
            (path/"trial-series.json").write_text(json.dumps({"requested_pairs": 2, "attempts": []}))
            series = summarize_archive(path)["series"]
            self.assertEqual(len(series), 1)
            self.assertFalse(series[0]["valid"])
            self.assertIsNone(series[0]["median_paired_ratios"])

    def test_startup_failure_without_manifest_is_preserved(self):
        with tempfile.TemporaryDirectory() as root:
            path = Path(root)
            attempt = path/"failed-startup"
            attempt.mkdir()
            (attempt/"result.json").write_text(json.dumps(summarize([], 2)))
            attempts = summarize_archive(path)["attempts"]
            self.assertEqual(len(attempts), 1)
            self.assertFalse(attempts[0]["result"]["valid"])

    def test_mixed_scenarios_cannot_be_aggregated(self):
        with self.assertRaises(ValueError):
            median_ratios([{"scenario_id": "a"}, {"scenario_id": "b"}])

    def test_legacy_cutoff_is_not_guessed(self):
        with tempfile.TemporaryDirectory() as root:
            path = Path(root)
            (path/"manifest.json").write_text(json.dumps({"scenario": {}, "scenario_id": "legacy", "client": "go"}))
            (path/"result.json").write_text(json.dumps({"elapsed_seconds": 10}))
            self.assertEqual(analyze(path)["checkpoints"], [])
            self.assertIn("legacy", analyze(path)["unavailable_reason"])

    def test_series_reserves_ledger_before_starting_worker(self):
        with tempfile.TemporaryDirectory() as root:
            path = Path(root)/"trial-series.json"
            def fail_worker(cmd):
                self.assertEqual(json.loads(path.read_text())["attempts"], [])
                return 1
            with patch("sys.argv", ["series", "--name", "trial", "--pairs", "1", "--results", root]), \
                 patch("series.subprocess.call", side_effect=fail_worker):
                self.assertEqual(run_series(), 1)
            self.assertEqual(json.loads(path.read_text())["attempts"][0]["exit_code"], 1)

    def test_startup_treatment_only_applies_to_right(self):
        with tempfile.TemporaryDirectory() as root:
            calls = []
            with patch("sys.argv", ["series", "--name", "startup", "--pairs", "1",
                                   "--left", "go", "--right", "go", "--right-initial-picker-threshold", "4",
                                   "--results", root, "--", "--pipeline"]), \
                 patch("series.subprocess.call", side_effect=lambda cmd: calls.append(cmd) or 0), \
                 patch("series.compare", return_value={}):
                self.assertEqual(run_series(), 0)
            self.assertNotIn("--initial-picker-threshold", calls[0])
            self.assertEqual(calls[1][-2:], ["--initial-picker-threshold", "4"])
            self.assertTrue(all("--pipeline" in cmd for cmd in calls))

    def test_partial_treatment_only_applies_to_right(self):
        with tempfile.TemporaryDirectory() as root:
            calls = []
            with patch("sys.argv", ["series", "--name", "partial", "--pairs", "1",
                                   "--left", "go", "--right", "go", "--right-prefer-partial",
                                   "--results", root, "--", "--pipeline"]), \
                 patch("series.subprocess.call", side_effect=lambda cmd: calls.append(cmd) or 0), \
                 patch("series.compare", return_value={}):
                self.assertEqual(run_series(), 0)
            self.assertNotIn("--prefer-partial", calls[0])
            self.assertIn("--prefer-partial", calls[1])
            self.assertTrue(all("--pipeline" in cmd for cmd in calls))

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
