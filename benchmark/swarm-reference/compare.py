#!/usr/bin/env python3
import argparse
import json
from pathlib import Path
import statistics


def compare(left, right):
    a, b = [json.loads((Path(p)/"manifest.json").read_text()) for p in (left, right)]
    if a["scenario_id"] != b["scenario_id"] or a["scenario"] != b["scenario"]:
        raise ValueError("scenario mismatch: refusing a library performance comparison")
    x, y = [json.loads((Path(p)/"result.json").read_text()) for p in (left, right)]
    if not x["valid"] or not y["valid"]:
        raise ValueError(f'incomplete attempt: left={x["success"]}/{x["expected"]}, right={y["success"]}/{y["expected"]}')
    return {"left": str(left), "right": str(right), "scenario_id": a["scenario_id"],
            "left_treatment": a["treatment"], "right_treatment": b["treatment"],
            "ratios_right_over_left": {k: y[k]/x[k] for k in
                ("p25_seconds", "p50_seconds", "p75_seconds", "t90_seconds", "t100_seconds")}}


def median_ratios(pairs):
    if not pairs or len({p["scenario_id"] for p in pairs}) != 1:
        raise ValueError("cannot aggregate empty or mixed-scenario pairs")
    return {key: statistics.median(p["ratios_right_over_left"][key] for p in pairs)
            for key in pairs[0]["ratios_right_over_left"]}


if __name__ == "__main__":
    p = argparse.ArgumentParser()
    p.add_argument("paths", nargs="+", type=Path, help="alternating left right archive directories")
    args = p.parse_args()
    if len(args.paths) % 2:
        p.error("provide a left and right directory for every pair")
    pairs = [compare(*args.paths[i:i+2]) for i in range(0,len(args.paths),2)]
    print(json.dumps({"pairs": pairs, "median_paired_ratios": median_ratios(pairs)}, indent=2))
