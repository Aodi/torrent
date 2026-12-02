#!/usr/bin/env python3
"""Aggregate sampled transfer checkpoints without treating a full copy as the entire curve."""
import argparse
import json
import math
from pathlib import Path

from run import sample_lines, write_json


def startup_metrics(streams, cutoff):
    metrics = {}
    for name, predicate in (
        ("first_verified_piece", lambda s: len(s.get("pieces") or []) >= 1),
        ("four_verified_pieces", lambda s: len(s.get("pieces") or []) >= 4),
        ("first_observed_payload_upload", lambda s: s.get("uploaded_bytes", 0) > 0),
    ):
        times = [next((s["elapsed_seconds"] for s in stream
                       if s["elapsed_seconds"] <= cutoff and predicate(s)), None)
                 for stream in streams[1:]]
        observed = sorted(t for t in times if t is not None)
        complete = bool(times) and len(observed) == len(times)
        metrics[name] = {"expected": len(times), "observed": len(observed),
                         "p50_seconds": observed[math.ceil(.5 * len(observed))-1] if complete else None,
                         "p90_seconds": observed[math.ceil(.9 * len(observed))-1] if complete else None}
    return metrics


def analyze(root):
    manifest = json.loads((root/"manifest.json").read_text())
    result = json.loads((root/"result.json").read_text())
    scenario = manifest["scenario"]
    if "cutoff_seconds" not in result:
        summary = {"scenario_id": manifest["scenario_id"], "client": manifest["client"],
                   "checkpoints": [], "resources": {},
                   "unavailable_reason": "legacy schema has no common cutoff_seconds"}
        write_json(root/"analysis.json", summary)
        return summary
    streams = []
    for i in range(scenario["leechers"]+1):
        streams.append([json.loads(line) for line in sample_lines(root, i)])
    positions = [0]*len(streams)
    checkpoints = []
    remaining = [.1,.25,.5,.75,.9]
    for second in range(1, math.ceil(result["cutoff_seconds"])+2):
        latest = []
        for i, stream in enumerate(streams):
            while positions[i]+1<len(stream) and stream[positions[i]+1]["elapsed_seconds"] <= second:
                positions[i] += 1
            latest.append(stream[positions[i]] if stream and stream[positions[i]]["elapsed_seconds"] <= second else {})
        leechers = latest[1:]
        # total_done/BytesCompleted do not have identical partial-byte semantics across engines.
        verified = sum(min(scenario["piece_size"], scenario["size"]-piece*scenario["piece_size"])
                       for s in leechers for piece in s.get("pieces") or [])
        progress = verified/(scenario["size"]*scenario["leechers"])
        while remaining and progress>=remaining[0]:
            fraction = remaining.pop(0)
            replicas = {}
            for s in leechers:
                for piece in s.get("pieces") or []:
                    replicas[piece] = replicas.get(piece,0)+1
            seed_upload = latest[0].get("uploaded_bytes",0)
            relay_upload = sum(s.get("uploaded_bytes",0) for s in leechers)
            checkpoints.append({"aggregate_progress_target": fraction, "elapsed_seconds": second,
                "aggregate_progress_observed":progress, "partial_pieces":sum(s.get("partial_pieces",0) for s in leechers),
                "verified_piece_copies":sum(replicas.values()), "unique_pieces_on_leechers":len(replicas),
                "pieces_with_two_copies":sum(n>=2 for n in replicas.values()),
                "seed_uploaded_bytes":seed_upload, "leecher_uploaded_bytes":relay_upload,
                "leecher_raw_upload_share":relay_upload/(seed_upload+relay_upload) if seed_upload+relay_upload else None,
                "hash_queue":sum(s.get("hash_queue",0) for s in leechers) if manifest["client"]=="go" else None})
    host = json.loads((root/"host.json").read_text())
    resource = {}
    if len(host)>1:
        first,last = host[0],host[-1]
        a,b = [[int(x) for x in s["stat"].split()[1:9]] for s in (first,last)]
        delta = [y-x for x,y in zip(a,b)]
        resource={"host_active_cpu_fraction":1-(delta[3]+delta[4])/sum(delta),
                  "host_iowait_fraction":delta[4]/sum(delta)}
    summary = {"scenario_id":manifest["scenario_id"],"client":manifest["client"],"treatment":manifest["treatment"],
               "checkpoints":checkpoints,"resources":resource,
               "startup":startup_metrics(streams, result["cutoff_seconds"]),
               "note":"Checkpoints combine latest per-peer samples; timing resolution is approximately one second."}
    write_json(root/"analysis.json",summary)
    return summary


if __name__=="__main__":
    p=argparse.ArgumentParser()
    p.add_argument("paths",type=Path,nargs="+")
    args=p.parse_args()
    for path in args.paths:
        print(json.dumps({"path":str(path),**analyze(path)}))
