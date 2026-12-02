// relay startet für PoC I im Netz-Namespace „Server“: TURN-Relay (UDP/TCP 3478,
// TLS 5349), SNI-Weiterleitung auf 443 und einen Senke-Dienst auf 9000 (für die
// Durchsatz-Kontrollmessung). Die Test-CA wird nach -ca geschrieben.
// PoC-Code, kein Produktcode.
package main

import (
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	latency "github.com/PanPakaPancake/DaemonicaRMM/poc/i-turn-latency"
)

func main() {
	ip := flag.String("ip", "10.0.2.2", "Adresse des Relays")
	ca := flag.String("ca", "", "Ziel für die Test-CA (PEM)")
	rcvbuf := flag.Int("relay-rcvbuf", 0, "Empfangspuffer der Relay-Sockets in Byte (0 = Standard)")
	backbuf := flag.Int("sni-backend-rcvbuf", 0, "Empfangspuffer der SNI-Weiterleitung zum Relay in Byte (0 = Standard)")
	flag.Parse()
	dir, err := os.MkdirTemp("", "poc-i-relay-")
	if err != nil {
		fail(err)
	}
	defer os.RemoveAll(dir)
	tlsCfg, caFile, err := latency.MakeTestPKI(dir)
	if err != nil {
		fail(err)
	}
	r, err := latency.StartRelay(*ip, tlsCfg, latency.RelayOptions{RelayReadBuffer: *rcvbuf})
	if err != nil {
		fail(err)
	}
	defer r.Close()
	router, err := latency.StartSNIRouterOpts(*ip+":443", map[string]string{latency.TURNHost: "127.0.0.1:5349"}, *backbuf)
	if err != nil {
		fail(err)
	}
	defer router.Close()
	sink, err := net.Listen("tcp4", *ip+":9000")
	if err != nil {
		fail(err)
	}
	go func() {
		for {
			c, err := sink.Accept()
			if err != nil {
				return
			}
			go func() { _, _ = io.Copy(io.Discard, c); c.Close() }()
		}
	}()
	// CA erst zum Schluss schreiben: Ihr Erscheinen heißt „bereit“.
	b, err := os.ReadFile(caFile)
	if err != nil {
		fail(err)
	}
	tmp := filepath.Join(filepath.Dir(*ca), ".ca.tmp")
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		fail(err)
	}
	if err := os.Rename(tmp, *ca); err != nil {
		fail(err)
	}
	fmt.Println("relay bereit auf", *ip, "(UDP 3478 und 443, TCP 3478, TLS 443)", "relay-rcvbuf", *rcvbuf, "sni-backend-rcvbuf", *backbuf)
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT)
	<-sig
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "relay:", err)
	os.Exit(1)
}
