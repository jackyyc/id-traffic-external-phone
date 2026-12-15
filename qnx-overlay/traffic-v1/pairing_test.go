package main

import (
	"bytes"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPairHandshakeSavesOnlyAnAcceptedRequest(t *testing.T) {
	path := filepath.Join(t.TempDir(), "proposed")
	peer := netip.MustParseAddr("10.173.189.11")
	pair := phonePairing{code: "482913"}
	for _, tc := range []struct {
		wire     string
		deadline time.Time
	}{
		{"PAIR 482914\n", time.Now().Add(time.Second)},
		{"PAIR 482913\n", time.Now().Add(-time.Second)},
	} {
		client := bytes.NewBufferString(tc.wire)
		ok, err := confirmPairRequest(client, path, pair, peer, tc.deadline)
		if ok || err != nil || client.String() != "PAIR_DENIED\n" {
			t.Fatal("bad or expired code passed pairing")
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatal("rejected request wrote a configuration")
		}
	}
	client := bytes.NewBufferString("PAIR 482913\n")
	ok, err := confirmPairRequest(client, path, pair, peer, time.Now().Add(time.Second))
	if err != nil || !ok || client.String() != "PAIR_SAVED\n" {
		t.Fatal("valid code did not receive a save acknowledgement")
	}
	configured, err := readPhonePairing(path)
	if err != nil || configured.peers != peer.String() || configured.code != pair.code {
		t.Fatal("enrollment did not save the connecting phone")
	}
}

func TestPairRequestAndPhoneSlots(t *testing.T) {
	first := netip.MustParseAddr("10.173.189.11")
	second := netip.MustParseAddr("10.173.189.12")
	if !readPairRequest(strings.NewReader("PAIR 482913\n"), first, "482913") {
		t.Fatal("valid first phone was rejected")
	}
	for _, bad := range []string{"PAIR 482914\n", "PAIR 482913", "PAIR 482913 extra\n", strings.Repeat("A", 1024)} {
		if readPairRequest(strings.NewReader(bad), first, "482913") {
			t.Fatal("invalid pairing request was accepted")
		}
	}
	if readPairRequest(strings.NewReader("PAIR 482913\n"), netip.MustParseAddr("127.0.0.1"), "482913") {
		t.Fatal("request outside the hotspot was accepted")
	}
	p, err := (phonePairing{code: "482913"}).withPeer(first)
	if err != nil || p.peers != first.String() {
		t.Fatal("first phone was not saved")
	}
	p, err = p.withPeer(second)
	if err != nil || p.peers != first.String()+","+second.String() {
		t.Fatal("second phone did not preserve the original priority")
	}
	if dup, err := p.withPeer(first); err != nil || dup != p {
		t.Fatal("duplicate enrollment modified the phone list")
	}
	if _, err := p.withPeer(netip.MustParseAddr("10.173.189.13")); err == nil {
		t.Fatal("a third phone was admitted")
	}
}

func TestPairCodeInitializesAndRetainsExistingCode(t *testing.T) {
	dir := t.TempDir()
	config, codeFile := filepath.Join(dir, "pairing.conf"), filepath.Join(dir, "code")
	args := []string{config, codeFile}
	if pairingCLI("prepare", args) != 0 {
		t.Fatal("unpaired preparation failed")
	}
	code, err := os.ReadFile(codeFile)
	if err != nil || !validPairCode(strings.TrimSpace(string(code))) {
		t.Fatal("first configuration did not create a six-digit code")
	}
	if _, err := os.Stat(config); !os.IsNotExist(err) {
		t.Fatal("preparation persisted an unconfirmed enrollment")
	}
	if err := os.WriteFile(config, []byte("482913 10.173.189.11\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if pairingCLI("prepare", args) != 0 {
		t.Fatal("second phone preparation failed")
	}
	code, err = os.ReadFile(codeFile)
	if err != nil || string(code) != "482913\n" {
		t.Fatal("existing phone code was changed during a second enrollment")
	}
}
