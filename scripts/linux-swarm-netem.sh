#!/usr/bin/env bash
set -euo pipefail

iface="${TORRENT_NETEM_IFACE:-lo}"
delay_ms="${TORRENT_NETEM_DELAY_MS:-25}"
loss_percent="${TORRENT_NETEM_LOSS_PERCENT:-0}"
tc_bin="${TORRENT_NETEM_TC:-/sbin/tc}"

if [[ $# -eq 0 ]]; then
  echo "usage: $0 command [args...]" >&2
  exit 2
fi

cleanup() {
  sudo -n "$tc_bin" qdisc del dev "$iface" root 2>/dev/null || true
}
trap cleanup EXIT INT TERM

cleanup
sudo -n "$tc_bin" qdisc add dev "$iface" root netem \
  delay "${delay_ms}ms" \
  loss "${loss_percent}%"

sudo -n "$tc_bin" qdisc show dev "$iface" >&2

"$@"
