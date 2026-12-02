#!/usr/bin/env python3
"""Alternate paired runs; stop on failure and preserve every attempted arm."""
import argparse
import json
from pathlib import Path
import subprocess
import sys

from compare import compare
from run import write_json


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("--name", required=True)
    p.add_argument("--pairs", type=int, default=5)
    p.add_argument("--left", choices=("go", "libtorrent"), default="go")
    p.add_argument("--right", choices=("go", "libtorrent"), default="libtorrent")
    p.add_argument("--right-pipeline", action="store_true")
    p.add_argument("--right-prefer-partial", action="store_true")
    p.add_argument("--right-initial-picker-threshold", type=int)
    p.add_argument("--right-role-aware", action="store_true")
    p.add_argument("--right-go-peer", type=Path)
    p.add_argument("--netem", action="store_true")
    p.add_argument("--results", type=Path, default=Path.home()/"breeze-benchmark"/"results")
    p.add_argument("args", nargs=argparse.REMAINDER)
    args = p.parse_args()
    if args.pairs < 1:
        p.error("pairs must be positive")
    extra = args.args[1:] if args.args[:1] == ["--"] else args.args
    scripts = Path(__file__).resolve().parent
    summary_path = args.results / f"{args.name}-series.json"
    if summary_path.exists():
        p.error("series already exists")
    summary = {"attempts": [], "pairs": [], "requested_pairs": args.pairs}
    args.results.mkdir(parents=True, exist_ok=True)
    try:
        with summary_path.open("x") as stream:
            json.dump(summary, stream)
    except FileExistsError:
        p.error("series already exists")
    for pair in range(1,args.pairs+1):
        for side in (("left", "right") if pair%2 else ("right", "left")):
            name = f"{args.name}-{side}-{pair:02d}"
            cmd = [sys.executable, str(scripts/"run.py"), "--client", getattr(args, side),
                   "--name", name, "--results", str(args.results), *extra]
            if side == "right":
                if args.right_go_peer:
                    cmd += ["--go-peer", str(args.right_go_peer)]
                if args.right_pipeline:
                    cmd += ["--pipeline"]
                if args.right_prefer_partial:
                    cmd += ["--prefer-partial"]
                if args.right_initial_picker_threshold is not None:
                    cmd += ["--initial-picker-threshold", str(args.right_initial_picker_threshold)]
                if args.right_role_aware:
                    cmd += ["--mode", "role-aware"]
            if args.netem:
                cmd = ["bash", str(scripts/"linux-netns.sh"), *cmd]
            print(f"pair={pair}/{args.pairs} side={side} client={getattr(args, side)}", flush=True)
            code = subprocess.call(cmd)
            summary["attempts"].append({"name": name, "exit_code": code})
            write_json(summary_path, summary)
            if code:
                print("stopping series on failure; inspect archived attempt", file=sys.stderr)
                return 1
        summary["pairs"].append(compare(args.results/f"{args.name}-left-{pair:02d}",
                                        args.results/f"{args.name}-right-{pair:02d}"))
        write_json(summary_path, summary)
    return 0


if __name__ == "__main__":
    sys.exit(main())
