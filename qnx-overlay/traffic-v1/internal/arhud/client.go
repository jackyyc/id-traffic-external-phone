// Package arhud is the optional, parked-only S2995 ordinary-mode output plugin.
// It consumes the receiver's selected frame and deadline, never raw phone data.
package arhud

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

const SocketPath = "/data/arhud-parked-overlay-traffic-v1/ipc/control.sock"
const RuntimePath = "/data/arhud-rgba-playback-lyric-app-v1/libar_rgba_runtime_playback.so"
const ExecutableSHA = "d9de23b22da47e6597799a477cecd9396e21a5b81a34123116f2ccd026dacb71"

// RuntimeSHA is set by the plugin package builder, tying this client to its SO.
var RuntimeSHA string

type Frame struct {
	Index      int
	ValidUntil time.Time
}
type Target struct {
	Version    int    `json:"version"`
	Backend    string `json:"backend"`
	Boot       string `json:"boot"`
	PID        int    `json:"pid"`
	Start      string `json:"start"`
	Instance   string `json:"instance"`
	RuntimeSHA string `json:"runtime_sha256"`
}
type Status struct {
	State     string
	Requested int
	Visible   int
	Draws     uint64
	Error     string `json:",omitempty"`
}
type Config struct {
	TargetFile string
	Notify     func(Status)
}

func processStart(raw []byte) (string, error) {
	end := bytes.LastIndexByte(raw, ')')
	if end < 0 {
		return "", errors.New("invalid process stat")
	}
	fields := strings.Fields(string(raw[end+1:]))
	if len(fields) < 20 {
		return "", errors.New("short process stat")
	}
	return fields[19], nil
}
func (t Target) alive() error {
	boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil || strings.TrimSpace(string(boot)) != t.Boot {
		return errors.New("HUD boot binding changed")
	}
	stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", t.PID))
	if err != nil {
		return err
	}
	start, err := processStart(stat)
	if err != nil || start != t.Start {
		return errors.New("HUD process binding changed")
	}
	return nil
}
func fileHash(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
func loadTarget(path string) (Target, error) {
	var t Target
	if err := privateTarget(path); err != nil {
		return t, err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return t, err
	}
	if len(raw) > 2048 {
		return t, errors.New("oversized HUD target")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err = dec.Decode(&t); err != nil {
		return t, err
	}
	var extra any
	if dec.Decode(&extra) != io.EOF {
		return t, errors.New("trailing HUD target data")
	}
	instance, e := strconv.ParseUint(t.Instance, 10, 64)
	if t.Version != 1 || t.Backend != "s2995-normal-traffic-v1" || t.PID <= 1 || t.Start == "" || e != nil || instance == 0 || len(RuntimeSHA) != 64 || t.RuntimeSHA != RuntimeSHA {
		return t, errors.New("incompatible HUD target or unbound plugin build")
	}
	if err = t.alive(); err != nil {
		return t, err
	}
	for path, want := range map[string]string{fmt.Sprintf("/proc/%d/exe", t.PID): ExecutableSHA, RuntimePath: RuntimeSHA} {
		got, e := fileHash(path)
		if e != nil || got != want {
			return t, errors.New("HUD executable/runtime hash mismatch")
		}
	}
	maps, err := os.ReadFile(fmt.Sprintf("/proc/%d/maps", t.PID))
	if err != nil || !strings.Contains(string(maps), " "+RuntimePath+"\n") {
		return t, errors.New("HUD runtime is not mapped by target")
	}
	return t, t.alive()
}
func ordinary(r [32]uint64, instance uint64) error {
	if r[0] != 1 || r[1] != instance || r[3] != 0 || r[7] != 0 || r[10] != 0 || r[11] == 0 || r[14] != 0 || r[15] != 0 || r[17] != 0 || r[18] != 0 {
		return errors.New("HUD instance, normal-mode or diagnostic-disabled check failed")
	}
	return nil
}
func selected(f Frame, now time.Time) (uint64, uint64, error) {
	if f.Index < -1 || f.Index >= 257 {
		return 0, 0, errors.New("invalid traffic frame")
	}
	ttl := f.ValidUntil.Sub(now) / time.Millisecond
	if f.Index < 0 || ttl <= 0 {
		return 0, 0, nil
	}
	if ttl > 1000 {
		ttl = 1000
	}
	return uint64(f.Index + 1), uint64(ttl), nil
}
func exchange(c *net.UnixConn, q [8]uint64) ([32]uint64, error) {
	var out [32]uint64
	var raw [64]byte
	var reply [256]byte
	for i, v := range q {
		binary.LittleEndian.PutUint64(raw[i*8:], v)
	}
	if err := c.SetDeadline(time.Now().Add(180 * time.Millisecond)); err != nil {
		return out, err
	}
	n, err := c.Write(raw[:])
	if err != nil {
		return out, err
	}
	if n != len(raw) {
		return out, io.ErrShortWrite
	}
	n, _, flags, _, err := c.ReadMsgUnix(reply[:], nil)
	if err != nil {
		return out, err
	}
	if n != len(reply) || flags&0x20 != 0 {
		return out, errors.New("invalid HUD reply size")
	}
	for i := range out {
		out[i] = binary.LittleEndian.Uint64(reply[i*8:])
	}
	return out, nil
}
func publish(ctx context.Context, t Target, frame Frame) ([32]uint64, error) {
	var empty [32]uint64
	if err := t.alive(); err != nil {
		return empty, err
	}
	d := net.Dialer{Timeout: 180 * time.Millisecond}
	connection, err := d.DialContext(ctx, "unixpacket", SocketPath)
	if err != nil {
		return empty, err
	}
	defer connection.Close()
	c := connection.(*net.UnixConn)
	if err = checkPeer(c, t.PID); err != nil {
		return empty, err
	}
	instance, _ := strconv.ParseUint(t.Instance, 10, 64)
	q := [8]uint64{1, instance}
	reply, err := exchange(c, q)
	if err != nil {
		return empty, err
	}
	if err = ordinary(reply, instance); err != nil {
		return empty, err
	}
	id := reply[27]
	if reply[2] > id {
		id = reply[2]
	}
	if id == ^uint64(0) {
		return empty, errors.New("HUD sequence exhausted")
	}
	key, ttl, err := selected(frame, time.Now())
	if err != nil {
		return empty, err
	}
	q[2], q[3], q[4], q[5] = id+1, 7, key, ttl
	reply, err = exchange(c, q)
	if err == nil {
		err = ordinary(reply, instance)
	}
	return reply, err
}
func standing(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	raw, err := exec.CommandContext(ctx, "/lge/app_ro/bin/rsi-send", "-n", "traffic-arhud", "get", "/drivingstate/vehicleDynamics/").Output()
	if err != nil || len(raw) > 8192 {
		return false
	}
	return isStanding(raw)
}

func isStanding(raw []byte) bool {
	i := bytes.IndexByte(raw, '{')
	if i < 0 {
		return false
	}
	var response struct {
		Status string `json:"status"`
		Data   []struct {
			Standing *bool `json:"vehicleIsStandingStill"`
		} `json:"data"`
	}
	return json.Unmarshal(raw[i:], &response) == nil && response.Status == "ok" && len(response.Data) == 1 && response.Data[0].Standing != nil && *response.Data[0].Standing
}

// Run is independent of the QNX renderer. Returning an error disables only HUD.
// No arcreator startup/restart, diagnostic request or navigation write occurs here.
func Run(ctx context.Context, cfg Config, current func(time.Time) Frame) (err error) {
	notify := func(s Status) {
		if cfg.Notify != nil {
			cfg.Notify(s)
		}
	}
	defer func() {
		if err != nil {
			notify(Status{State: "FAULT", Requested: -1, Visible: -1, Error: err.Error()})
		}
	}()
	release, e := producerLock()
	if e != nil {
		return e
	}
	defer release()
	target, e := loadTarget(cfg.TargetFile)
	if e != nil {
		return e
	}
	defer func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		defer cancel()
		_, _ = publish(stopCtx, target, Frame{Index: -1})
	}()
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	parked := false
	var checked time.Time
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
		if time.Since(checked) >= 400*time.Millisecond {
			parked = standing(ctx)
			checked = time.Now()
		}
		now := time.Now()
		frame := Frame{Index: -1}
		state := "WAITING_PARK"
		if parked {
			frame = current(now)
			state = "READY"
		}
		reply, e := publish(ctx, target, frame)
		if e != nil {
			return e
		}
		visible := -1
		if reply[26] >= 3 && reply[26] < 260 {
			visible = int(reply[26]) - 3
		}
		if visible >= 0 {
			state = "DISPLAYING"
		}
		notify(Status{State: state, Requested: frame.Index, Visible: visible, Draws: reply[25]})
	}
}
