#!/bin/sh
# PoC I: Latenzmessung mit drei Netz-Namespaces (als root):
#
#   poc-i-client (Gerät + Techniker, Messprozess)  10.0.1.2
#        │ veth
#   poc-i-wan    (Router; hier verzögert/verwirft NFQUEUE die Pakete)
#        │ veth
#   poc-i-server (TURN-Relay, SNI-Weiterleitung auf 443)  10.0.2.2
#
# Alle Schnittstellen mit MTU 1500 und ohne TSO/GSO/GRO, damit jedes Paket echte
# Größe hat und ein Verlust genau ein Paket trifft. Nichts davon verändert das Netz
# des Rechners selbst; beim Beenden wird alles entfernt.
set -eu
cd "$(dirname "$0")"
C=poc-i-client W=poc-i-wan S=poc-i-server
cleanup() {
  [ -n "${RELAY_PID:-}" ] && kill "$RELAY_PID" 2>/dev/null || true
  for n in $C $W $S; do ip netns del $n 2>/dev/null || true; done
  rm -rf /etc/netns/$C /tmp/poc-i-ca.pem
}
cleanup
trap cleanup EXIT

# Neue Namespaces dürfen nur Verfahren aus tcp_allowed_congestion_control des Rechners
# wählen. Fehlt CUBIC dort (z. B. in manchen Cloud-Containern), wird es nur mit
# POC_I_ALLOW_CC=1 ergänzt, weil das eine Einstellung des ganzen Rechners ist.
if ! sysctl -n net.ipv4.tcp_allowed_congestion_control | grep -qw cubic; then
  if [ "${POC_I_ALLOW_CC:-}" = 1 ]; then
    sysctl -qw net.ipv4.tcp_allowed_congestion_control="$(sysctl -n net.ipv4.tcp_allowed_congestion_control) cubic"
  else
    echo "CUBIC ist auf diesem Rechner nicht freigegeben; mit POC_I_ALLOW_CC=1 erneut starten."; exit 1
  fi
fi
for n in $C $W $S; do ip netns add $n; ip -n $n link set lo up; done
ip link add c0 netns $C type veth peer name c1 netns $W
ip link add s0 netns $S type veth peer name s1 netns $W
ip -n $C addr add 10.0.1.2/24 dev c0
ip -n $W addr add 10.0.1.1/24 dev c1
ip -n $W addr add 10.0.2.1/24 dev s1
ip -n $S addr add 10.0.2.2/24 dev s0
setup_if() {
  ip -n "$1" link set "$2" mtu 1500 up
  ip netns exec "$1" ethtool -K "$2" tso off gso off gro off >/dev/null 2>&1 || echo "Hinweis: ethtool -K $2 nicht möglich"
}
setup_if $C c0; setup_if $W c1; setup_if $W s1; setup_if $S s0
ip -n $C route add default via 10.0.1.1
ip -n $S route add default via 10.0.2.1
ip netns exec $W sysctl -qw net.ipv4.ip_forward=1
# Staukontrolle: Windows-Agents und Browser-Rechner nutzen CUBIC (Standard unter Windows
# und den meisten Linux-Distributionen). Der Relay-Server ist einstellbar (Standard CUBIC,
# Vergleich mit POC_I_SERVER_CC=bbr).
ip netns exec $C sysctl -qw net.ipv4.tcp_congestion_control=cubic
ip netns exec $S sysctl -qw net.ipv4.tcp_congestion_control="${POC_I_SERVER_CC:-cubic}"
# Rückfallweg über TCP/TLS: kleinere Sendewarteschlangen (TCP_NOTSENT_LOWAT) auf Gerät,
# Techniker und Relay. Gilt nur in den Test-Namespaces. Im Produkt setzen Agent und Relay
# das je Socket.
if [ -n "${POC_I_TCP_LOWAT:-}" ]; then
  ip netns exec $C sysctl -qw net.ipv4.tcp_notsent_lowat="$POC_I_TCP_LOWAT"
  ip netns exec $S sysctl -qw net.ipv4.tcp_notsent_lowat="$POC_I_TCP_LOWAT"
fi
ip netns exec $W iptables-legacy -A FORWARD -i c1 -j NFQUEUE --queue-num 1 --queue-bypass
ip netns exec $W iptables-legacy -A FORWARD -i s1 -j NFQUEUE --queue-num 2 --queue-bypass

mkdir -p /etc/netns/$C
printf '127.0.0.1 localhost\n10.0.2.2 turn.daemonica.test\n' > /etc/netns/$C/hosts

go build -o /tmp/poc-i-relay ./cmd/relay
go test -c -o /tmp/poc-i.test .
ip netns exec $S /tmp/poc-i-relay -ip 10.0.2.2 -ca /tmp/poc-i-ca.pem \
  -relay-rcvbuf "${POC_I_RELAY_RCVBUF:-0}" -sni-backend-rcvbuf "${POC_I_SNI_RCVBUF:-0}" &
RELAY_PID=$!
i=0; while [ ! -f /tmp/poc-i-ca.pem ]; do i=$((i+1)); [ $i -gt 100 ] && { echo "Relay startet nicht"; exit 1; }; sleep 0.1; done

echo "TCP_NOTSENT_LOWAT: Clients $(ip netns exec $C sysctl -n net.ipv4.tcp_notsent_lowat), Relay $(ip netns exec $S sysctl -n net.ipv4.tcp_notsent_lowat)"
echo "Staukontrolle: Clients $(ip netns exec $C sysctl -n net.ipv4.tcp_congestion_control), Relay $(ip netns exec $S sysctl -n net.ipv4.tcp_congestion_control)"
POC_I_CA=/tmp/poc-i-ca.pem POC_I_WAN_NS=/var/run/netns/$W \
  ip netns exec $C /tmp/poc-i.test -test.v -test.count=1 -test.timeout 90m "$@"
