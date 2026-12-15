package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/netip"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

type phonePairing struct {
	code  string
	peers string
}

const pairWindow = 180 * time.Second

func validPairCode(code string) bool {
	return len(code) == 6 && code[0] != '0' && strings.Trim(code, "0123456789") == ""
}

func validPairIP(ip netip.Addr) bool {
	if !ip.Is4() {
		return false
	}
	a := ip.As4()
	return a[0] == 10 && a[1] == 173 && a[2] == 189 && a[3] >= 2 && a[3] <= 254
}

func readPhonePairing(path string) (phonePairing, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return phonePairing{}, nil
	}
	if err != nil {
		return phonePairing{}, err
	}
	fields := strings.Fields(string(data))
	if len(fields) != 2 || !validPairCode(fields[0]) {
		return phonePairing{}, errors.New("invalid phone pairing file")
	}
	streams, err := newPhoneStreams(fields[1], false)
	if err != nil {
		return phonePairing{}, err
	}
	for _, stream := range streams {
		if !validPairIP(stream.ip) {
			return phonePairing{}, errors.New("paired IP outside hotspot")
		}
	}
	return phonePairing{fields[0], fields[1]}, nil
}

func (p phonePairing) withPeer(ip netip.Addr) (phonePairing, error) {
	if !validPairCode(p.code) || !validPairIP(ip) {
		return p, errors.New("invalid enrollment")
	}
	address := ip.String()
	if p.peers == "" {
		p.peers = address
		return p, nil
	}
	peers := strings.Split(p.peers, ",")
	for _, existing := range peers {
		if existing == address {
			return p, nil
		}
	}
	if len(peers) >= 2 {
		return p, errors.New("phone slots full")
	}
	p.peers += "," + address
	return p, nil
}

func readPairRequest(input io.Reader, peer netip.Addr, code string) bool {
	if !validPairIP(peer) {
		return false
	}
	line, err := bufio.NewReaderSize(input, 16).ReadSlice('\n')
	return err == nil && string(line) == "PAIR "+code+"\n"
}

func confirmPairRequest(conn io.ReadWriter, path string, pair phonePairing, peer netip.Addr, deadline time.Time) (bool, error) {
	if !readPairRequest(conn, peer, pair.code) || !time.Now().Before(deadline) {
		_, _ = fmt.Fprintln(conn, "PAIR_DENIED")
		return false, nil
	}
	updated, err := pair.withPeer(peer)
	if err == nil {
		err = writeAtomic(path, []byte(updated.code+" "+updated.peers+"\n"))
	}
	if err != nil {
		_, _ = fmt.Fprintln(conn, "PAIR_DENIED")
		return false, err
	}
	_, _ = fmt.Fprintln(conn, "PAIR_SAVED")
	return true, nil
}

func servePairing(ctx context.Context, listener *net.TCPListener, path string, pair phonePairing, deadline time.Time) error {
	for attempts := 0; attempts < 5; {
		if ctx.Err() != nil || !time.Now().Before(deadline) {
			return errors.New("pairing window ended")
		}
		_ = listener.SetDeadline(time.Now().Add(350 * time.Millisecond))
		conn, err := listener.AcceptTCP()
		if err != nil {
			if e, ok := err.(net.Error); ok && e.Timeout() {
				continue
			}
			return err
		}
		peer := conn.RemoteAddr().(*net.TCPAddr).AddrPort().Addr().Unmap()
		until := time.Now().Add(1500 * time.Millisecond)
		if deadline.Before(until) {
			until = deadline
		}
		_ = conn.SetDeadline(until)
		saved, err := confirmPairRequest(conn, path, pair, peer, deadline)
		_ = conn.Close()
		if err != nil {
			return err
		}
		if saved {
			return nil
		}
		attempts++
	}
	return errors.New("pairing attempt limit reached")
}

func pairingCLI(action string, args []string) int {
	if len(args) != 2 {
		return 2
	}
	config, codeFile := args[0], args[1]
	pair, err := readPhonePairing(config)
	if err != nil {
		return 3
	}
	switch action {
	case "prepare":
		if len(strings.Split(pair.peers, ",")) >= 2 {
			return 5
		}
		if pair.code == "" {
			number, err := rand.Int(rand.Reader, big.NewInt(900000))
			if err != nil {
				return 3
			}
			pair.code = fmt.Sprint(number.Int64() + 100000)
		}
		if writeAtomic(codeFile, []byte(pair.code+"\n")) != nil {
			return 3
		}
	case "serve":
		code, err := os.ReadFile(codeFile)
		if err != nil {
			return 3
		}
		selected := strings.TrimSpace(string(code))
		if !validPairCode(selected) || (pair.code != "" && pair.code != selected) {
			return 3
		}
		pair.code = selected
		listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(10, 173, 189, 1), Port: 47801})
		if err != nil {
			return 4
		}
		defer listener.Close()
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		if servePairing(ctx, listener, config, pair, time.Now().Add(pairWindow)) != nil {
			return 4
		}
	default:
		return 2
	}
	return 0
}
