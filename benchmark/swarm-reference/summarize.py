#!/usr/bin/env python3
"""Export a compact ledger, keeping every archived attempt including failures."""
import argparse
import json
from pathlib import Path

from compare import compare, median_ratios
from run import read_json, write_json


def summarize(root):
    attempts = []
    for path in sorted(root.iterdir()):
        result = read_json(path / "result.json") if path.is_dir() else None
        manifest = read_json(path / "manifest.json") if path.is_dir() else None
        if result is None:
            continue
        attempts.append({"name": path.name, "manifest": manifest,
                         "result": {k: v for k, v in result.items() if k != "peers"},
                         "analysis": read_json(path / "analysis.json")})
    series = []
    for path in sorted(root.glob("*-series.json")):
        ledger = json.loads(path.read_text())
        name = path.name.removesuffix("-series.json")
        pairs, errors = [], []
        for pair in range(1, ledger["requested_pairs"] + 1):
            left, right = (root / f"{name}-{side}-{pair:02d}" for side in ("left", "right"))
            try:
                pairs.append(compare(left, right))
            except (OSError, ValueError, KeyError) as exc:
                errors.append({"pair": pair, "error": str(exc)})
        valid = not errors and len(pairs) == ledger["requested_pairs"]
        ratios = None
        if valid:
            try:
                ratios = median_ratios(pairs)
            except ValueError as exc:
                valid = False
                errors.append({"error": str(exc)})
        series.append({"name": name, "ledger": ledger, "valid": valid, "errors": errors,
                       "median_paired_ratios": ratios})
    return {"schema": 1, "archive_root": str(root), "attempts": attempts, "series": series}


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("root", type=Path)
    parser.add_argument("output", type=Path)
    args = parser.parse_args()
    write_json(args.output, summarize(args.root))
