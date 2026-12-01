#!/usr/bin/env bash
set -euo pipefail
# A private network namespace confines tc to benchmark peers, not the host or Docker bridge.
if [[ "${1:-}" != --inside ]]; then
  caller_uid="$(id -u)"
  caller_gid="$(id -g)"
  caller_home="$HOME"
  exec sudo -n env SWARM_DELAY_MS="${SWARM_DELAY_MS:-25}" SWARM_LOSS_PCT="${SWARM_LOSS_PCT:-0}" \
    unshare --net -- bash "$0" --inside "$caller_uid" "$caller_gid" "$caller_home" "$@"
fi
shift
caller_uid="$1" caller_gid="$2" caller_home="$3"
shift 3
delay_ms="${SWARM_DELAY_MS:-25}"
loss_pct="${SWARM_LOSS_PCT:-0}"
[[ "$delay_ms" =~ ^[0-9]+([.][0-9]+)?$ && "$loss_pct" =~ ^[0-9]+([.][0-9]+)?$ ]] || exit 2
calibration="$(mktemp /tmp/breeze-netem-XXXXXX)"
trap 'rm -f -- "$calibration"' EXIT
ip link set lo up
ip link set lo mtu 1500
tc qdisc add dev lo root netem limit 10000 delay "${delay_ms}ms" loss "${loss_pct}%"
{ ip link show lo; tc -s qdisc show dev lo; ping -c 5 -i 0.1 -W 2 127.0.0.1; } > "$calibration"
chmod 644 "$calibration"
setpriv --reuid "$caller_uid" --regid "$caller_gid" --init-groups \
  env HOME="$caller_home" SWARM_NETWORK="netns-loopback-delay${delay_ms}ms-loss${loss_pct}pct" \
  SWARM_NETEM_CALIBRATION="$calibration" "$@"
