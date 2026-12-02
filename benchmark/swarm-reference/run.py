#!/usr/bin/env python3
"""Same-fixture, independent-process library comparison. Runtime files stay off-repo."""
import argparse
import hashlib
import json
import math
import os
from pathlib import Path
import shutil
import statistics
import subprocess
import sys
import tarfile
import tempfile
import time


def write_json(path, value):
    path = Path(path)
    tmp = path.with_suffix(path.suffix + ".tmp")
    tmp.write_text(json.dumps(value, ensure_ascii=False) + "\n")
    tmp.replace(path)


def read_json(path):
    try:
        return json.loads(Path(path).read_text())
    except (OSError, ValueError):
        return None


def digest(path):
    h = hashlib.sha256()
    with Path(path).open("rb") as stream:
        for block in iter(lambda: stream.read(1 << 20), b""):
            h.update(block)
    return h.hexdigest()


def sample_lines(archive, index):
    name = f"peer-{index}.samples"
    path = archive / name
    if path.exists():
        return path.read_text().splitlines()
    bundle = archive / "observations.tar.gz"
    if bundle.exists():
        with tarfile.open(bundle) as tar:
            try:
                return tar.extractfile(name).read().decode().splitlines()
            except KeyError:
                pass
    return []


def write_fixture_payload(payload, size, piece):
    """Write deterministic, piece-distinct content and reject hash collisions."""
    pieces = 0
    seen = set()
    with Path(payload).open("wb") as stream:
        for index, offset in enumerate(range(0, size, piece)):
            length = min(piece, size-offset)
            data = hashlib.shake_256(b"breeze-swarm-piece-v2:" + index.to_bytes(8, "big")).digest(length)
            content_hash = hashlib.sha256(data).digest()
            if content_hash in seen:
                raise ValueError("fixture piece content collision")
            seen.add(content_hash)
            stream.write(data)
            pieces += 1
    if pieces != math.ceil(size/piece):
        raise ValueError("fixture piece count mismatch")
    return pieces


def compact(archive):
    files = sorted([*archive.glob("peer-*.*"), *archive.glob("config-*.json")])
    if not files:
        return
    with tarfile.open(archive/"observations.tar.gz", "w:gz") as tar:
        for path in files:
            tar.add(path, arcname=path.name)
    for path in files:
        path.unlink()


def summarize(records, expected):
    """Never infer success from an absence of reported failures."""
    by_id, duplicates, unexpected = {}, [], []
    for r in records:
        idx = r.get("peer_index")
        if idx not in range(expected + 1):
            unexpected.append(r)
            continue
        if idx in by_id:
            duplicates.append(idx)
        else:
            by_id[idx] = dict(r)
    for idx in range(expected + 1):
        if idx not in by_id:
            by_id[idx] = {"peer_index": idx, "error": "missing terminal record"}
    for idx in duplicates:
        by_id[idx]["error"] = "duplicate terminal records"
    peers = [by_id[i] for i in range(expected + 1)]
    success = [r for r in peers[1:] if not r.get("error") and
               isinstance(r.get("completion_seconds"), (int, float)) and
               math.isfinite(r["completion_seconds"]) and r["completion_seconds"] > 0]
    times = sorted(r["completion_seconds"] for r in success)
    all_ok = len(success) == expected and not peers[0].get("error") and not unexpected
    result = {"success": len(success), "expected": expected, "valid": all_ok,
              "failures": expected - len(success), "peers": peers, "unexpected_records": unexpected}
    for name, q in (("p25", .25), ("p50", .5), ("p75", .75), ("t90", .9), ("t100", 1)):
        result[name + "_seconds"] = times[math.ceil(q * expected) - 1] if all_ok else None
    result["std_seconds"] = statistics.pstdev(times) if all_ok else None
    result["gini"] = (sum((2*i+1-len(times))*v for i,v in enumerate(times)) /
                      (len(times)*sum(times))) if all_ok else None
    return result


def invalidate(result, error):
    result["valid"] = False
    result["error"] = error
    for key in ("p25_seconds", "p50_seconds", "p75_seconds", "t90_seconds",
                "t100_seconds", "std_seconds", "gini"):
        result[key] = None


def distribution(archive, records, size):
    seed = records[0].get("final", {}).get("uploaded_bytes", 0)
    leecher = sum(r.get("final", {}).get("uploaded_bytes", 0) for r in records[1:])
    during = sum(r.get("uploaded_at_completion", 0) if r.get("completion_seconds") is not None
                 else r.get("final", {}).get("uploaded_bytes", 0) for r in records[1:])
    copies = {}
    for idx in range(1, len(records)):
        seen = set()
        for line in sample_lines(archive, idx):
            s = json.loads(line)
            for piece in s.get("pieces") or []:
                if piece not in seen:
                    seen.add(piece)
                    copies.setdefault(piece, []).append(s["elapsed_seconds"])
    delays = [sorted(v)[1]-min(v) for v in copies.values() if len(v) > 1]
    return {"seed_upload_bytes": seed, "leecher_upload_bytes": leecher,
            "leecher_upload_before_completion": during, "leecher_upload_after_completion": leecher-during,
            "leecher_raw_upload_share": leecher/(seed+leecher) if seed+leecher else None,
            "pieces_seen_on_leechers": len(copies), "pieces_seen_twice": len(delays),
            "first_to_second_copy_median_seconds": statistics.median(delays) if delays else None,
            "swarm_upload_ratio": (seed+leecher)/(size*(len(records)-1)),
            "excess_payload_bytes": max(0, sum(r.get("final", {}).get("downloaded_bytes", 0)
                                               for r in records[1:])-size*(len(records)-1))
                                      if all(not r.get("error") for r in records) else None,
            "piece_sampling_seconds": 1,
            "note": "Raw upload share includes retransmitted payload; not an exact useful relay ratio."}


def lt_worker(config):
    import libtorrent as lt
    c = read_json(config)
    prefix = Path(c["control"]) / f'peer-{c["index"]}'
    settings = {"enable_dht": False, "enable_lsd": False, "enable_upnp": False,
                "enable_natpmp": False, "enable_incoming_utp": False, "enable_outgoing_utp": False,
                "allow_multiple_connections_per_ip": True, "ignore_limits_on_local_network": False,
                "close_redundant_connections": c.get("drop_mutually_complete_peers", False),
                "listen_interfaces": f'127.0.0.1:{c["port"]}', "upload_rate_limit": c["upload_bps"],
                "download_rate_limit": c["download_bps"], "unchoke_slots_limit": c["slots"],
                "connections_limit": c["connections"], "connection_speed": 8}
    session = lt.session(settings)
    session.set_peer_id(lt.sha1_hash(b"-LT2080-" + f'{c["index"]:012d}'.encode()))
    params = lt.add_torrent_params()
    params.ti = lt.torrent_info(c["torrent"])
    params.save_path = c["data"]
    params.flags &= ~(lt.torrent_flags.auto_managed | lt.torrent_flags.paused)
    params.flags |= lt.torrent_flags.disable_pex
    if c["index"] != 0:
        params.flags |= lt.torrent_flags.paused
    handle = session.add_torrent(params)
    handle.set_max_connections(c["connections"])
    if c["index"] == 0:
        deadline = time.monotonic() + 60
        while not handle.status().is_seeding:
            if time.monotonic() > deadline:
                raise TimeoutError("seed verification timed out")
            time.sleep(.02)
    write_json(str(prefix) + ".ready", {"ready": True, "libtorrent_version": lt.version})
    stop = Path(c["control"]) / "stop"
    start = Path(c["control"]) / "start"
    while not start.exists():
        if stop.exists():
            return
        time.sleep(.02)
    start_ns = read_json(start)
    if c["index"]:
        handle.resume()
    completion = None
    uploaded_at_completion = 0
    next_connect = next_sample = 0
    with Path(str(prefix) + ".samples").open("w") as stream:
        while True:
            now = time.monotonic()
            stopping = stop.exists()
            status = handle.status(lt.status_flags_t.query_pieces)
            if c["index"] and completion is None and status.is_seeding:
                completion = (time.time_ns() - start_ns) / 1e9
                uploaded_at_completion = status.total_payload_upload
                write_json(str(prefix) + ".complete", {"completion_seconds": completion})
            if now >= next_connect and c["index"] and completion is None and not stopping:
                for port in c["targets"]:
                    handle.connect_peer(("127.0.0.1", port))
                next_connect = now + 2
            if now >= next_sample or stopping:
                info = handle.get_peer_info()
                pieces = [i for i, have in enumerate(status.pieces) if have]
                last = {"elapsed_seconds": (time.time_ns()-start_ns)/1e9,
                        "uploaded_bytes": status.total_payload_upload,
                        "downloaded_bytes": status.total_payload_download,
                        "bytes_completed": status.total_done, "complete_pieces": len(pieces),
                        "pieces": pieces, "partial_pieces": len(handle.get_download_queue()),
                        "connections": status.num_peers, "neighbors": [str(p.ip) for p in info],
                        "active_upload_peers": sum(p.payload_up_speed > 0 for p in info),
                        "active_download_peers": sum(p.payload_down_speed > 0 for p in info),
                        "redundant_bytes": status.total_redundant_bytes}
                stream.write(json.dumps(last) + "\n")
                stream.flush()
                next_sample = now + 1
            if stopping:
                break
            time.sleep(.02)
    write_json(str(prefix) + ".final", {"peer_index": c["index"], "completion_seconds": completion,
               "uploaded_at_completion": uploaded_at_completion, "final": last,
               "error": "" if c["index"] == 0 or completion is not None else "incomplete at common stop"})
    session.pause()


def make_fixture(root, size, piece):
    import libtorrent as lt
    seed = root / "seed"
    seed.mkdir()
    payload = seed / "payload.bin"
    piece_count = write_fixture_payload(payload, size, piece)
    fs = lt.file_storage()
    fs.add_file("payload.bin", size)
    creator = lt.create_torrent(fs, piece, lt.create_torrent.v1_only)
    lt.set_piece_hashes(creator, str(seed))
    torrent = root / "fixture.torrent"
    torrent.write_bytes(lt.bencode(creator.generate()))
    return torrent, str(lt.torrent_info(str(torrent)).info_hash()), digest(payload), piece_count


def run(args):
    import libtorrent as lt
    if args.leechers < 1 or args.size <= 0 or args.fanout < 0:
        raise ValueError("positive size/leechers and non-negative fanout required")
    args.results = args.results.resolve()
    args.results.mkdir(parents=True, exist_ok=True)
    # Refuse collisions; every attempt, including startup errors, gets its own archive.
    archive = args.results / args.name
    archive.mkdir()
    runtime_parent = args.runtime.resolve()
    runtime_parent.mkdir(parents=True, exist_ok=True)
    root = Path(tempfile.mkdtemp(prefix="swarm-", dir=runtime_parent))
    processes, logs, records = [], [], []
    error = ""
    host_samples = []
    started = time.monotonic()
    try:
        torrent, infohash, expected_sha, piece_count = make_fixture(root, args.size, args.piece_size)
        shutil.copy2(torrent, archive / "fixture.torrent")
        scenario = {"schema": 1, "infohash": infohash, "payload_sha256": expected_sha,
                    "size": args.size, "piece_size": args.piece_size, "piece_count": piece_count,
                    "fixture_content": "unique-pieces-v2", "seeds": 1,
                    "leechers": args.leechers, "connections": args.connections, "slots": args.slots,
                    "fanout": args.fanout, "discovery": "direct", "topology": "ring-v1",
                    "reinject_seconds": 2, "seed_upload_bps": args.seed_upload_bps,
                    "leecher_upload_bps": args.leecher_upload_bps,
                    "leecher_download_bps": args.leecher_download_bps,
                    "network": os.environ.get("SWARM_NETWORK", "host-loopback-unshaped"), "storage_device": os.stat(root).st_dev,
                    "completion_policy": "relay-until-common-stop",
                    "completed_peer_connections": "drop" if args.drop_mutually_complete_peers else "retain",
                    "poll_millis": 20,
                    "timeout_seconds": args.timeout, "start_policy": "all-ready-barrier"}
        identity = hashlib.sha256(json.dumps(scenario, sort_keys=True).encode()).hexdigest()
        manifest = {"scenario_id": identity, "scenario": scenario, "client": args.client,
                    "reference_version": lt.version, "python": sys.version,
                    "runner_sha256": digest(__file__),
                    "treatment": {"pipeline": args.pipeline, "prefer_partial": args.prefer_partial,
                                  "initial_picker_threshold": args.initial_picker_threshold, "choker_mode": args.mode,
                                  "stall_seconds": args.stall_seconds, "steal_grace_millis": args.steal_grace_millis},
                    "gomaxprocs": 1, "cpu_count": os.cpu_count(), "start_unix_ns": time.time_ns()}
        if args.client == "libtorrent":
            defaults = lt.default_settings()
            # Match Go's DropMutuallyCompletePeers=false; completed peers still relay.
            defaults["close_redundant_connections"] = args.drop_mutually_complete_peers
            manifest["effective_engine_options"] = {k: defaults[k] for k in (
                "unchoke_interval", "optimistic_unchoke_interval", "num_optimistic_unchoke_slots",
                "choking_algorithm", "seed_choking_algorithm", "request_timeout", "piece_timeout",
                "whole_pieces_threshold", "max_out_request_queue", "initial_picker_threshold",
                "prioritize_partial_pieces", "close_redundant_connections")}
        else:
            manifest["effective_engine_options"] = {"upload_choker": args.mode,
                "drop_mutually_complete_peers": args.drop_mutually_complete_peers,
                "round_seconds": 1, "optimistic_slots": 2, "piece_quota": 4,
                "request_pipeline": args.pipeline, "prefer_partial": args.prefer_partial,
                "initial_picker_threshold": args.initial_picker_threshold, "request_stall_seconds": args.stall_seconds,
                "pipeline_min": 2, "pipeline_max": 64, "pipeline_queue_seconds": 2}
        write_json(archive / "manifest.json", manifest)
        if os.environ.get("SWARM_NETEM_CALIBRATION"):
            shutil.copy2(os.environ["SWARM_NETEM_CALIBRATION"], archive / "netem-calibration.txt")
        if args.client == "go":
            manifest["binary_sha256"] = digest(args.go_peer)
            manifest["binary_build_info"] = subprocess.check_output([args.go, "version", "-m", str(args.go_peer)], text=True)
        write_json(archive / "manifest.json", manifest)
        for idx in range(args.leechers + 1):
            data = root / "seed" if idx == 0 else root / f"data-{idx}"
            data.mkdir(exist_ok=True)
            targets = [args.base_port] + [args.base_port+1+(idx-1+d)%args.leechers
                                         for d in range(1,min(args.fanout,args.leechers-1)+1)]
            config = {"index": idx, "port": args.base_port+idx,
                      "upload_bps": args.seed_upload_bps if idx == 0 else args.leecher_upload_bps,
                      "download_bps": 0 if idx == 0 else args.leecher_download_bps,
                      "connections": args.connections, "slots": args.slots,
                      "torrent": str(torrent), "data": str(data), "control": str(root), "targets": targets,
                      "pipeline": args.pipeline, "prefer_partial": args.prefer_partial,
                      "initial_picker_threshold": args.initial_picker_threshold, "choker_mode": args.mode,
                      "drop_mutually_complete_peers": args.drop_mutually_complete_peers,
                      "stall_seconds": args.stall_seconds, "steal_grace_millis": args.steal_grace_millis}
            path = root / f"config-{idx}.json"
            write_json(path, config)
            log = (archive / f"peer-{idx}.log").open("w")
            logs.append(log)
            cmd = [str(args.go_peer), str(path)] if args.client == "go" else [sys.executable, __file__, "--worker", str(path)]
            processes.append(subprocess.Popen(cmd, stdout=log, stderr=log, env={**os.environ, "GOMAXPROCS": "1"}))
        deadline = time.monotonic() + 90
        while not all((root / f"peer-{i}.ready").exists() for i in range(len(processes))):
            if any(p.poll() is not None for p in processes):
                raise RuntimeError("peer exited during readiness; see peer logs")
            if time.monotonic() > deadline:
                raise TimeoutError("readiness timeout")
            time.sleep(.05)
        write_json(root / "start", time.time_ns())
        started = time.monotonic()
        next_host = 0
        while time.monotonic() - started < args.timeout:
            if time.monotonic() >= next_host:
                host_samples.append({"elapsed": time.monotonic()-started,
                                 "loadavg": Path("/proc/loadavg").read_text().strip(),
                                 "stat": Path("/proc/stat").read_text().splitlines()[0],
                                 "diskstats": Path("/proc/diskstats").read_text(),
                                 "meminfo": Path("/proc/meminfo").read_text(),
                                 "peers": [{"index": i, "stat": Path(f"/proc/{p.pid}/stat").read_text()}
                                           for i,p in enumerate(processes) if Path(f"/proc/{p.pid}/stat").exists()]})
                next_host = time.monotonic()+1
            if all((root / f"peer-{i}.complete").exists() for i in range(1,len(processes))):
                break
            if any(p.poll() is not None for p in processes):
                raise RuntimeError("peer exited during transfer; see logs")
            time.sleep(.2)
    except Exception as exc:
        error = f"{type(exc).__name__}: {exc}"
    finally:
        cutoff_seconds = time.monotonic()-started
        write_json(root / "stop", {"unix_ns": time.time_ns()})
        if os.environ.get("SWARM_NETEM_CALIBRATION"):
            for name, cmd in (("netem-final", ["tc", "-s", "-j", "qdisc", "show", "dev", "lo"]),
                              ("tcp-final", ["ss", "-tin"])):
                try:
                    completed = subprocess.run(cmd, capture_output=True, text=True)
                    text = completed.stdout+completed.stderr
                except OSError as exc:
                    text = str(exc)
                (archive / f"{name}.txt").write_text(text)
        stop_deadline = time.monotonic() + 15
        for p in processes:
            try:
                p.wait(timeout=max(.01, stop_deadline-time.monotonic()))
            except subprocess.TimeoutExpired:
                p.terminate()
                try:
                    p.wait(timeout=2)
                except subprocess.TimeoutExpired:
                    p.kill()
                    p.wait()
        for log in logs:
            log.close()
        try:
            for idx in range(args.leechers+1):
                r = read_json(root / f"peer-{idx}.final")
                if r is not None:
                    if idx and not r.get("error"):
                        path = root / f"data-{idx}" / "payload.bin"
                        try:
                            r["sha256"] = digest(path) if path.exists() else "missing"
                            if r["sha256"] != expected_sha:
                                r["error"] = "SHA-256 mismatch"
                        except OSError as exc:
                            r["error"] = f"SHA-256 verification failed: {exc}"
                    records.append(r)
            for path in root.glob("peer-*.*"):
                shutil.copy2(path, archive / path.name)
            for path in root.glob("config-*.json"):
                shutil.copy2(path, archive / path.name)
            result = summarize(records, args.leechers)
            if error:
                invalidate(result, error)
            # Persist terminal records even if post-processing encounters damaged samples.
            write_json(archive / "result.json", result)
            try:
                result["distribution"] = distribution(archive, result["peers"], args.size)
            except (OSError, ValueError, KeyError) as exc:
                error = f"observation analysis failed: {exc}"
                invalidate(result, error)
            result.update({"error": error, "cutoff_seconds": cutoff_seconds,
                           "run_elapsed_seconds": time.monotonic()-started})
            write_json(archive / "result.json", result)
            write_json(archive / "host.json", host_samples)
            compact(archive)
            print(json.dumps({k:v for k,v in result.items() if k != "peers"}), flush=True)
        finally:
            # mkdtemp created this exact child; never remove the user-supplied parent.
            shutil.rmtree(root)
    return 0 if result["valid"] and not error else 1


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("--worker", type=Path)
    p.add_argument("--client", choices=("go", "libtorrent"), default="go")
    p.add_argument("--go-peer", type=Path, default=Path("./swarm-peer"))
    p.add_argument("--go", default="go")
    p.add_argument("--size", type=int, default=128 << 20)
    p.add_argument("--piece-size", type=int, default=4 << 20)
    p.add_argument("--leechers", type=int, default=50)
    p.add_argument("--connections", type=int, default=30)
    p.add_argument("--slots", type=int, default=16)
    p.add_argument("--fanout", type=int, default=3)
    p.add_argument("--base-port", type=int, default=43100)
    p.add_argument("--seed-upload-bps", type=int, default=12_500_000)
    p.add_argument("--leecher-upload-bps", type=int, default=2_500_000)
    p.add_argument("--leecher-download-bps", type=int, default=0)
    p.add_argument("--timeout", type=float, default=240)
    p.add_argument("--pipeline", action="store_true")
    p.add_argument("--prefer-partial", action="store_true", help="Go-only final-heap partial preference")
    p.add_argument("--initial-picker-threshold", type=int, default=0, help="Go-only random/partial startup below this verified piece count")
    p.add_argument("--drop-mutually-complete-peers", action="store_true",
                   help="Drop connections between peers that are both complete (production lifecycle)")
    p.add_argument("--mode", choices=("round-robin", "role-aware"), default="round-robin")
    p.add_argument("--stall-seconds", type=int, default=10)
    p.add_argument("--steal-grace-millis", type=int, default=0)
    p.add_argument("--runtime", type=Path, default=Path.home()/"breeze-benchmark"/"runtime")
    p.add_argument("--results", type=Path, default=Path.home()/"breeze-benchmark"/"results")
    p.add_argument("--name", default=time.strftime("%Y%m%d-%H%M%S"))
    args = p.parse_args()
    if args.worker:
        lt_worker(args.worker)
        return 0
    return run(args)


if __name__ == "__main__":
    sys.exit(main())
