package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"id6x/traffic/internal/arhud"
	"io"
	"log"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
)

type status struct {
	HUD           arhud.Status
	Version       string
	Link          bool
	InputFresh    bool
	Image         int
	Renderer      bool
	Applied       int
	Navigation    string
	NavLink       string
	ActivePhone   string
	LinkedPhones  string
	ThemeLayout   string
	ThemeFollow   string
	ThemeColor    string
	ThemeSource   string
	AppliedLayout string
	AppliedColor  string
	Pairing       string
}

const releaseVersion = "2.2.7"

type renderedCard struct{ frame, variant int }

func (s *state) inputStatus(now time.Time) (bool, bool) {
	peer, fresh := s.linkStatus(now)
	return peer.IsValid(), fresh
}

func serveUDP(ctx context.Context, sock *net.UDPConn, streams phoneStreams, token string, ack bool, nav *navCache, theme themeControl, navLink *navLinkControl, guidance *guidanceSession) {
	send := func(data []byte, peer netip.AddrPort) {
		_ = sock.SetWriteDeadline(time.Now().Add(100 * time.Millisecond))
		_, _ = sock.WriteToUDPAddrPort(data, peer)
	}
	buf := make([]byte, maxPacket+1)
	for ctx.Err() == nil {
		n, peer, err := sock.ReadFromUDPAddrPort(buf)
		if err != nil {
			if ctx.Err() == nil {
				log.Printf("UDP receiver stopped: %v", err)
			}
			return
		}
		stream := streams.lookup(peer.Addr().Unmap())
		if stream == nil {
			continue
		}
		now := time.Now()
		p, err := parse(buf[:n], token)
		if err != nil || (p.Theme != "" && !p.validTheme(token)) {
			continue
		}
		if p.Kind == "probe" {
			if !ack || !p.validProbe(token) || !stream.acceptProbe(p, peer, now) {
				continue
			}
			active, _ := streams.active(now)
			testAllowed := false
			switch p.Probe {
			case "stop":
				optedIn := navLink.enabled && p.NavLink == "on" && p.authenticatedNavLink(token)
				if stream.stopRelay(p, peer, now, active == stream, optedIn) {
					if data := nav.replyOperation(p, token, now, true); len(data) > 0 {
						reply, _ := json.Marshal(map[string]any{
							"m": "ack", "v": p.Version, "tok": token, "seq": *p.Seq, "ts": *p.Timestamp,
							"session_id": p.Session, "nav_link_state": "standby", "nav_link_ack_mac": p.navLinkReceipt(token, "standby"),
						})
						send(reply, peer)
						send(data, peer)
					}
				}
			case "test":
				if active == nil || active == stream {
					// A test may use an idle instrument, but cannot take it
					// over from an already active sender.
					incoming := p
					incoming.Kind, incoming.NavLink = "hb", ""
					testAllowed = stream.accept(incoming, peer, now)
				}
			}
			send(p.probeReply(token, guidance.status(now), navLink.carLife.guidance.status(now), testAllowed), peer)
			continue
		}
		if p.Theme != "" && !stream.currentPeer(peer, p.Session, now) && stream.currentProbe(peer, p.Session, now) {
			if stream.acceptProbe(p, peer, now) {
				select {
				case theme.requests <- themeRequest{p, peer, stream}:
				default:
					send(theme.reply(p, token, "busy", false), peer)
				}
			}
			continue
		}
		if (p.Test || p.Theme != "") && !stream.currentPeer(peer, p.Session, now) {
			continue
		}
		incoming := p
		signedNavLink := p.NavLink != "" && p.authenticatedNavLink(token)
		if !signedNavLink {
			incoming.NavLink = ""
		}
		if p.Test && *p.Light != -1 {
			// A lower-priority bridge can receive its test receipt but cannot
			// leave a synthetic frame queued for a later source handoff.
			if active, _ := streams.active(now); active != stream {
				incoming.Kind = "hb"
			}
		}
		if !stream.accept(incoming, peer, now) {
			continue
		}
		active, _ := streams.active(now)
		if p.Theme != "" {
			select {
			case theme.requests <- themeRequest{p, peer, stream}:
			default:
				_ = sock.SetWriteDeadline(time.Now().Add(100 * time.Millisecond))
				_, _ = sock.WriteToUDPAddrPort(theme.reply(p, token, "busy", active == stream), peer)
			}
			continue
		}
		linkStatus := "off"
		if signedNavLink && p.NavLink == "on" {
			linkStatus = "not_selected"
			if active == stream {
				linkStatus = navLink.status(stream, now)
			}
		} else if signedNavLink && active == stream {
			linkStatus = navLink.status(stream, now)
		}
		if ack {
			a := struct {
				Kind      string `json:"m"`
				Version   string `json:"v"`
				Token     string `json:"tok"`
				Seq       int32  `json:"seq"`
				Timestamp int64  `json:"ts"`
				Session   string `json:"session_id,omitempty"`
				Display   *bool  `json:"test_selected,omitempty"`
				NavLink   string `json:"nav_link_state,omitempty"`
				LinkMAC   string `json:"nav_link_ack_mac,omitempty"`
			}{Kind: "ack", Version: p.Version, Token: token, Seq: *p.Seq, Timestamp: *p.Timestamp, Session: p.Session}
			if p.Test {
				selected := active == stream && incoming.Kind == "tl"
				a.Display = &selected
			}
			if signedNavLink {
				a.NavLink, a.LinkMAC = linkStatus, p.navLinkReceipt(token, linkStatus)
			}
			data, _ := json.Marshal(a)
			sock.SetWriteDeadline(time.Now().Add(100 * time.Millisecond))
			_, _ = sock.WriteToUDPAddrPort(data, peer)
		}
		if linkStatus == "ready" || linkStatus == "standby" {
			if data := nav.reply(p, token, now); len(data) > 0 {
				_ = sock.SetWriteDeadline(time.Now().Add(100 * time.Millisecond))
				_, _ = sock.WriteToUDPAddrPort(data, peer)
			}
		}
	}
}

// rendererReply separates the traffic phase deadline from the display lease.
func rendererReply(connection string, nonce uint64, v view, variant int) (string, int64) {
	ms := v.lease.Milliseconds()
	if v.index < 0 || ms < 1 {
		return fmt.Sprintf("HIDE %s %d %d\n", connection, nonce, variant), 0
	}
	if ms > 1000 {
		ms = 1000
	}
	return fmt.Sprintf("STATE %s %d %d %d %d\n", connection, nonce, v.index, ms, variant), ms
}

// runRenderer owns the pipe writer. There is only one STATE per renderer POLL.
func runRenderer(ctx context.Context, args []string, assetID string, streams phoneStreams, theme *atomic.Value, ready *atomic.Bool, applied *atomic.Value) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	boundCommand(cmd)
	cmd.Stderr = os.Stderr
	cmd.WaitDelay = time.Second
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err = cmd.Start(); err != nil {
		return err
	}
	defer func() { ready.Store(false); applied.Store(renderedCard{-2, -1}); cancel(); _ = cmd.Wait() }()

	var id [8]byte
	if _, err = rand.Read(id[:]); err != nil {
		return err
	}
	connection := hex.EncodeToString(id[:])
	var lastNonce uint64
	lastIndex, lastLease := -1, int64(0)
	var nextReport time.Time
	stage := "handshake"
	defer func() {
		if ctx.Err() == nil {
			fmt.Fprintf(os.Stderr, "AGL_RENDER event=exit reason=%s poll=%d index=%d lease_ms=%d\n", stage, lastNonce, lastIndex, lastLease)
		}
	}()
	lines := make(chan string)
	var scanErr error // Published before close(lines).
	go func() {
		defer close(lines)
		scan := bufio.NewScanner(out)
		scan.Buffer(make([]byte, 128), 256)
		for scan.Scan() {
			select {
			case lines <- scan.Text():
			case <-ctx.Done():
				return
			}
		}
		scanErr = scan.Err()
	}()
	send := func(line string) error {
		stage = "write"
		if p, ok := in.(*os.File); ok {
			_ = p.SetWriteDeadline(time.Now().Add(500 * time.Millisecond))
		}
		_, err := io.WriteString(in, line)
		return err
	}
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	lastActivity := time.Now()
	lastView := streams.current(lastActivity)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case line, ok := <-lines:
			if !ok {
				stage = "eof"
				if scanErr != nil {
					stage = "scan"
					return fmt.Errorf("renderer read: %w", scanErr)
				}
				return io.EOF
			}
			stage = "protocol"
			lastActivity = time.Now()
			parts := strings.Fields(line)
			if !ready.Load() {
				stage = "handshake"
				if len(parts) != 2 || parts[0] != "READY" || parts[1] != assetID {
					return fmt.Errorf("renderer asset/handshake mismatch")
				}
				if err = send("HELLO " + connection + "\n"); err != nil {
					return err
				}
				ready.Store(true)
				continue
			}
			if len(parts) < 3 || parts[1] != connection {
				return errors.New("invalid renderer message")
			}
			switch parts[0] {
			case "APPLIED":
				if len(parts) != 4 {
					return errors.New("invalid renderer receipt")
				}
				n, e := strconv.Atoi(parts[2])
				variant, variantErr := strconv.Atoi(parts[3])
				if e != nil || n < -1 || n >= frameCount || variantErr != nil ||
					variant < -1 || variant >= len(variants) || (n >= 0 && variant < 0) {
					return errors.New("invalid applied image")
				}
				applied.Store(renderedCard{n, variant})
			case "POLL":
				if len(parts) != 3 {
					return errors.New("invalid renderer poll")
				}
				nonce, e := strconv.ParseUint(parts[2], 10, 32)
				if e != nil || nonce <= lastNonce {
					return errors.New("invalid renderer nonce")
				}
				lastNonce = nonce
				v := streams.current(lastActivity)
				variant := theme.Load().(themeState).variant()
				reply, ms := rendererReply(connection, nonce, v, variant)
				lastIndex, lastLease = v.index, ms
				if ms == 0 {
					lastIndex = -1
				} else if raw := v.lease.Milliseconds(); raw > 5000 && !lastActivity.Before(nextReport) {
					fmt.Fprintf(os.Stderr, "AGL_RENDER event=clamp reason=lease poll=%d index=%d lease_ms=%d source_ms=%d\n", nonce, v.index, ms, raw)
					nextReport = lastActivity.Add(30 * time.Second)
				}
				err = send(reply)
				if err != nil {
					return err
				}
				lastView = v
			default:
				return errors.New("unknown renderer message")
			}
		case now := <-tick.C:
			if now.Sub(lastActivity) > 8*time.Second {
				stage = "timeout"
				return errors.New("renderer response timeout")
			}
			if !ready.Load() {
				continue
			}
			v := streams.current(now)
			if lastView.index >= 0 && (v.index < 0 || v.generation != lastView.generation) {
				lastIndex, lastLease = -1, 0
				if err = send("CLEAR " + connection + "\n"); err != nil {
					return err
				}
				lastView = v
			}
		}
	}
}

func main() {
	hudTarget := flag.String("arhud-target", "", "optional parked-only normal-mode HUD target; empty disables HUD")
	showVersion := flag.Bool("version", false, "print the receiver release version")
	bootAction := flag.String("autostart", "", "manage the authorized local startup configuration")
	commandTimeout := flag.Duration("command-timeout", 0, "run a bounded local management command")
	locked := flag.Bool("control-lock", false, "serialize a tool management command")
	peerOnly := flag.String("peer-ip", "", "one or two allowed phone IPv4 addresses, in display priority order")
	listen := flag.String("listen", "10.173.189.1:47800", "IPv4 UDP address")
	tokenFile := flag.String("token-file", "", "file containing the phone's configured shared code")
	unpaired := flag.Bool("unpaired", false, "run the instrument and UI without phone listeners")
	phonePairing := flag.String("phone-pairing", "", "local six-digit phone enrollment file")
	pairAction := flag.String("pairing", "", "manage a local phone pairing window")
	assetID := flag.String("asset-id", "", "expected concatenated fingerprints for the renderer variants")
	themeFile := flag.String("theme-file", "", "local layout and theme-follow preference file")
	statusFile := flag.String("status-file", "", "local state file")
	enableNav := flag.Bool("nav-sync", false, "poll the factory navigation destination")
	enableNavLink := flag.Bool("nav-link", true, "allow the active phone to link to factory navigation")
	enableGuard := flag.Bool("route-guard", false, "enable the runtime route-protection service for opted-in CarLife sessions")
	guardProbe := flag.String("route-guard-probe", "", "read-only readiness check: origin or both")
	yellow := flag.Bool("yellow", true, "allow a four-second yellow phase after fresh green")
	voiceFile := flag.String("red-voice-file", "", "WAV for the red-light prompt")
	voiceDevice := flag.String("red-voice-device", "", "ALSA device for the red-light prompt")
	ack := flag.Bool("ack", true, "return protocol receipt")
	flag.Parse()
	if *showVersion {
		fmt.Println("ID traffic " + releaseVersion)
		return
	}
	args := flag.Args()
	if *pairAction != "" {
		os.Exit(pairingCLI(*pairAction, args))
	}
	if *bootAction != "" {
		os.Exit(bootCLI(*bootAction, args))
	}
	if *commandTimeout != 0 || *locked {
		os.Exit(manage(args, *commandTimeout, *locked))
	}
	if *guardProbe != "" {
		if *guardProbe != "origin" && *guardProbe != "both" {
			log.Fatal("invalid route protection probe")
		}
		if err := probeRouteGuard(context.Background(), rsiGet, *guardProbe == "both"); err != nil {
			log.Fatal(err)
		}
		return
	}
	if len(args) == 0 || len(*assetID) != len(variants)*16 {
		log.Fatal("required: -asset-id and renderer command after --")
	}
	if *unpaired && (*tokenFile != "" || *peerOnly != "") {
		log.Fatal("unpaired mode cannot use a legacy shared code or peer list")
	}
	if *phonePairing != "" && (*unpaired || *tokenFile != "" || *peerOnly != "") {
		log.Fatal("conflicting enrollment and legacy settings")
	}
	if _, err := hex.DecodeString(*assetID); err != nil {
		log.Fatal("invalid asset id")
	}
	pref, err := readThemePreference(*themeFile)
	if err != nil {
		log.Fatal(err)
	}
	var theme atomic.Value
	theme.Store(themeState{pref, "night", "fallback"})
	var streams phoneStreams
	var sock *net.UDPConn
	var token string
	pairing := "LEGACY"
	if *unpaired {
		pairing = "UNPAIRED"
	} else {
		peers := *peerOnly
		if *phonePairing != "" {
			configured, err := readPhonePairing(*phonePairing)
			if err != nil || configured.peers == "" {
				log.Fatal("invalid phone enrollment")
			}
			token, peers, pairing = configured.code, configured.peers, "PAIRED"
		} else {
			tokenBytes, err := os.ReadFile(*tokenFile)
			if err != nil {
				log.Fatal(err)
			}
			token = strings.TrimSpace(string(tokenBytes))
		}
		streams, err = newPhoneStreams(peers, *yellow)
		if err != nil {
			log.Fatal(err)
		}
		if len(token) < 1 || len(token) > 128 {
			log.Fatal("invalid shared code length")
		}
		address, err := net.ResolveUDPAddr("udp4", *listen)
		if err != nil {
			log.Fatal(err)
		}
		sock, err = net.ListenUDP("udp4", address)
		if err != nil {
			log.Fatal(err)
		}
		defer sock.Close()
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	var hudStatus atomic.Value
	hudStatus.Store(arhud.Status{State: "DISABLED", Requested: -1, Visible: -1})
	if *hudTarget != "" {
		go runHUD(ctx, *hudTarget, streams, &hudStatus)
	}
	var ready atomic.Bool
	var applied atomic.Value
	applied.Store(renderedCard{-2, -1})
	var voice *redVoice
	if *voiceFile != "" && *voiceDevice != "" {
		voice = &redVoice{file: *voiceFile, device: *voiceDevice}
	}
	var nav *navCache
	guidance := &guidanceSession{}
	if !*unpaired && *enableNav {
		nav = &navCache{}
		go nav.poll(ctx, guidance)
	}
	carLife := &carLifeStatus{}
	if !*unpaired {
		go carLife.poll(ctx)
	}
	go followTheme(ctx, *themeFile, &theme, guidance, carLife, streams)
	navLink := &navLinkControl{enabled: !*unpaired && *enableNav && *enableNavLink, guard: *enableGuard, carLife: carLife}
	var udpDone chan struct{}
	if !*unpaired {
		go navLink.run(ctx, streams)
		themeBridge := themeControl{*themeFile, &theme, &applied, make(chan themeRequest, 1)}
		go themeBridge.run(ctx, sock, streams, token)
		udpDone = make(chan struct{})
		go func() {
			defer close(udpDone)
			serveUDP(ctx, sock, streams, token, *ack, nav, themeBridge, navLink, guidance)
		}()
	}
	rendererDone := make(chan error, 1)
	go func() { rendererDone <- runRenderer(ctx, args, *assetID, streams, &theme, &ready, &applied) }()
	rendererEnded := false
	failed := false
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	if *statusFile != "" {
		defer os.Remove(*statusFile)
	}
	var previous status
	first := true
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
		case <-udpDone:
			failed = ctx.Err() == nil
			cancel()
		case err := <-rendererDone:
			rendererEnded = true
			if ctx.Err() == nil {
				log.Printf("renderer stopped; leaving session for verified cleanup: %v", err)
				failed = true
			}
			cancel()
		case now := <-tick.C:
			if ready.Load() {
				voice.poll(ctx, streams, now)
			}
			activePhone, linkedPhones, fresh := streams.summary(now)
			activeStream, _ := streams.active(now)
			selected := theme.Load().(themeState)
			receipt := applied.Load().(renderedCard)
			current := status{
				HUD:     hudStatus.Load().(arhud.Status),
				Version: releaseVersion, Pairing: pairing,
				Link: activePhone != "", InputFresh: fresh, Image: streams.current(now).index,
				Renderer: ready.Load(), Applied: receipt.frame, Navigation: nav.summary(now),
				ActivePhone: activePhone, LinkedPhones: linkedPhones, NavLink: navLink.status(activeStream, now),
				ThemeLayout: selected.layout, ThemeFollow: selected.follow,
				ThemeColor: selected.color, ThemeSource: selected.source,
			}
			if receipt.variant >= 0 {
				v := variants[receipt.variant]
				current.AppliedLayout, current.AppliedColor = v.layout, v.color
			}
			if current != previous || first {
				if *statusFile != "" {
					if err := writeStatus(*statusFile, current); err != nil {
						log.Printf("status file: %v", err)
					}
				}
				first = false
				previous = current
			}
		}
	}
	if sock != nil {
		_ = sock.Close()
	}
	voice.wait()
	if !rendererEnded {
		<-rendererDone
	}
	if failed {
		if *statusFile != "" {
			_ = os.Remove(*statusFile)
		}
		os.Exit(1)
	}
}

func manage(args []string, timeout time.Duration, locked bool) int {
	if len(args) == 0 || timeout < 0 || timeout > 2*time.Minute || locked && timeout != 0 {
		return 2
	}
	if locked {
		unlock, err := controlLock()
		if err != nil {
			log.Printf("management lock: %v", err)
			return 1
		}
		defer unlock()
	}
	base, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx := base
	if timeout != 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(base, timeout)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	boundCommand(cmd)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			log.Print("management command timed out")
			return 124
		}
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() > 0 {
			return exit.ExitCode()
		}
		log.Printf("management command failed: %v", err)
		return 1
	}
	return 0
}

func writeStatus(path string, value status) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return writeAtomic(path, append(data, '\n'))
}

func writeAtomic(path string, data []byte) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".traffic-state-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = file.Write(data)
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(file.Name(), path)
}
