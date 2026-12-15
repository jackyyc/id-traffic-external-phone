//go:build linux

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

//go:embed autostart/launch.sh autostart/worker.sh autostart/disable.sh
var bootScripts embed.FS

const (
	bootRoot    = "/data/id6x-traffic-v1"
	wlanStartup = "/lge/app_rw/wlan/wlan_startup.sh"
	wlanHook    = "/data/lge/wlan/hook.sh"
	bootOpUnit  = "id6x-traffic-autostart-config.service"
	bootOpPath  = "/run/id6x-traffic-autostart-operation"
	bootResult  = "/run/id6x-traffic-autostart-result"
	managedCall = "# BEGIN ID6X_TRAFFIC_AUTOSTART\n" +
		"if [ -x /data/lge/wlan/hook.sh ]; then\n" +
		"    /data/lge/wlan/hook.sh </dev/null >/dev/null 2>&1 &\n" +
		"fi\n# END ID6X_TRAFFIC_AUTOSTART\n"
	ownedHook = "#!/bin/sh\n# ID6X traffic autostart\n" +
		"if [ -r /data/id6x-traffic-v1/boot/launch.sh ]; then\n" +
		"    /bin/sh /data/id6x-traffic-v1/boot/launch.sh </dev/null >/dev/null 2>&1 &\n" +
		"fi\nexit 0\n"
)

// The supported original structure on S2995. The optional existing
// autoconnect entry is preserved and is never installed by this manager.
const wlanBody = `
BCM89359_PCIE_ID="vendor=0x14e4 device=0x43ef"
AW690_PCIE_ID="vendor=0x1b4b device=0x2b43"

CURRENT_PCIE_ID=$(/lge/app_rw/wlan/wlanmgr -c get_pcie_id)

echo $CURRENT_PCIE_ID

if [ "$CURRENT_PCIE_ID" == "$AW690_PCIE_ID" ]; then
 echo "wlanmgr start up"
 /lge/app_rw/wlan/wlanmgr
else
 echo "wlanmgr.infi start up"
 /lge/app_rw/wlan/infi/wlanmgr
fi
`

type bootManager struct {
	root, startup, hook string
	authority           func() bool
}

func (m bootManager) local(name string) string { return filepath.Join(m.root, "boot", name) }

func wlanRootAuthorized() bool {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, "/bin/systemctl", "show", "wlanmgr.service",
		"-p", "User", "-p", "ExecStart", "-p", "MainPID").Output()
	if err != nil {
		return false
	}
	pid := directRootWlanPID(string(output))
	if pid == "" {
		return false
	}
	data, err := os.ReadFile("/proc/" + pid + "/status")
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "Uid:") {
			fields := strings.Fields(line)
			return len(fields) == 5 && fields[1] == "0" && fields[2] == "0" && fields[4] == "0"
		}
	}
	return false
}

func directRootWlanPID(output string) string {
	props := make(map[string]string)
	for _, line := range strings.Split(output, "\n") {
		if key, val, ok := strings.Cut(line, "="); ok {
			props[key] = val
		}
	}
	user, ok := props["User"]
	if !ok || (user != "" && user != "root" && user != "0") ||
		!strings.Contains(props["ExecStart"], "argv[]=/bin/sh "+wlanStartup+" ;") {
		return ""
	}
	pid := props["MainPID"]
	if pid == "" || pid == "0" || strings.Trim(pid, "0123456789") != "" {
		return ""
	}
	return pid
}

func ownedDirectory(path string) error {
	for {
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if !info.IsDir() || info.Mode().Perm()&0022 != 0 || info.Sys().(*syscall.Stat_t).Uid != 0 {
			return errors.New("untrusted directory")
		}
		parent := filepath.Dir(path)
		if parent == path {
			return nil
		}
		path = parent
	}
}

func trustedRead(path string) ([]byte, os.FileInfo, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0022 != 0 ||
		info.Sys().(*syscall.Stat_t).Uid != 0 || info.Size() > 32*1024 {
		return nil, nil, errors.New("untrusted file")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 32*1024+1))
	if err == nil && len(data) > 32*1024 {
		err = errors.New("oversize file")
	}
	return data, info, err
}

func supportedStartup(original string) bool {
	if !strings.HasPrefix(original, "#!/bin/bash\n") {
		return false
	}
	// Normalize horizontal padding only for recognizing the original branch.
	lines := strings.Split(original, "\n")
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], " \t")
	}
	body := strings.TrimPrefix(strings.Join(lines, "\n"), "#!/bin/bash\n")
	body = strings.TrimPrefix(body, "/lge/app_rw/wlan/autoconnect-boot.sh >/dev/null 2>&1 &\n")
	return strings.TrimSpace(body) == strings.TrimSpace(wlanBody)
}

func (m bootManager) layout() (base []byte, installed bool, reason string) {
	if err := ownedDirectory(filepath.Dir(m.startup)); err != nil {
		return nil, false, "files"
	}
	start, _, err := trustedRead(m.startup)
	if err != nil {
		return nil, false, "files"
	}
	hook, _, err := trustedRead(m.hook)
	if err != nil && !os.IsNotExist(err) {
		return nil, false, "shared"
	}
	const prefix = "#!/bin/bash\n"
	if bytes.HasPrefix(start, []byte(prefix+managedCall)) {
		base = append([]byte(prefix), start[len(prefix+managedCall):]...)
		backup, _, err := trustedRead(m.local("wlan.original"))
		if err != nil || !supportedStartup(string(base)) || !bytes.Equal(backup, base) || string(hook) != ownedHook {
			return nil, false, "conflict"
		}
		return base, true, ""
	}
	if !supportedStartup(string(start)) || (hook != nil && string(hook) != ownedHook) {
		return nil, false, "shared"
	}
	return start, false, ""
}

var smackFileAttrs = []string{"security.SMACK64", "security.SMACK64EXEC", "security.SMACK64MMAP"}

// Each staged file is synced, syntax-checked, and replaced on its own volume.
// Startup is committed only after the owned hook is complete.
func bootWrite(path string, data []byte, mode os.FileMode, shell bool) error {
	return bootReplace(path, data, mode, shell, nil)
}

func bootReplace(path string, data []byte, mode os.FileMode, shell bool, expected *[]byte) error {
	if err := ownedDirectory(filepath.Dir(path)); err != nil {
		return err
	}
	old, info, err := trustedRead(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if expected != nil && !bytes.Equal(old, *expected) {
		return errors.New("unexpected file content")
	}
	if bytes.Equal(data, old) && info != nil && info.Mode().Perm() == mode {
		return nil
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".id6x-autostart-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if info != nil {
		stat := info.Sys().(*syscall.Stat_t)
		if err := f.Chown(0, int(stat.Gid)); err != nil {
			return err
		}
		for _, key := range smackFileAttrs {
			buf := make([]byte, 256)
			n, err := syscall.Getxattr(path, key, buf)
			switch {
			case err == nil:
				if err = syscall.Setxattr(f.Name(), key, buf[:n], 0); err != nil {
					return err
				}
			case errors.Is(err, syscall.ENODATA):
				if err = syscall.Removexattr(f.Name(), key); err != nil && !errors.Is(err, syscall.ENODATA) {
					return err
				}
			case !errors.Is(err, syscall.ENOTSUP):
				return err
			}
		}
	}
	if err = f.Chmod(mode); err != nil {
		return err
	}
	if _, err = f.Write(data); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if shell {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		err = exec.CommandContext(ctx, "/bin/sh", "-n", f.Name()).Run()
		cancel()
		if err != nil {
			return err
		}
	}
	live, liveInfo, err := trustedRead(path)
	if (err != nil && !os.IsNotExist(err)) || (info == nil) != (liveInfo == nil) || !bytes.Equal(old, live) {
		return errors.New("file changed during setup")
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return err
	}
	return syncBootDir(filepath.Dir(path))
}

func syncBootDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

func makeBootDir(path string, mode os.FileMode) error {
	if err := ownedDirectory(filepath.Dir(path)); err != nil {
		return err
	}
	if err := os.Mkdir(path, mode); err != nil && !os.IsExist(err) {
		return err
	}
	return ownedDirectory(path)
}

func (m bootManager) attested() bool {
	data, info, err := trustedRead(filepath.Join(m.root, "autostart-recovery"))
	return err == nil && info.Mode().Perm() == 0600 && string(data) == "LOCAL_RECOVERY_VERIFIED\n"
}

func (m bootManager) enabled() bool {
	_, _, err := trustedRead(m.local("enabled"))
	return err == nil
}

// An install may arm an existing managed entry, but cannot register an entry.
func (m bootManager) enableExisting() (receipt, reason string) {
	if err := ownedDirectory(m.local(".")); err != nil {
		return "", "files"
	}
	marker := m.local("enabled")
	if _, _, err := trustedRead(marker); err == nil {
		return "TRAFFIC_AUTOSTART_RETAINED_COLD_BOOT_PENDING", ""
	} else if !os.IsNotExist(err) {
		return "", "files"
	}
	if _, attached, reason := m.layout(); reason != "" {
		return "", reason
	} else if !attached {
		return "", "entry"
	}
	if !m.authority() {
		return "", "authority"
	}
	if !m.attested() {
		return "", "recovery"
	}
	if !m.launcherReady() {
		return "", "launcher"
	}
	if err := bootWrite(marker, nil, 0600, false); err != nil {
		return "", "files"
	}
	return "TRAFFIC_AUTOSTART_CONFIGURED", ""
}

func (m bootManager) disable() error {
	if err := ownedDirectory(m.local(".")); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	if _, _, err := trustedRead(m.local("enabled")); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	if err := os.Remove(m.local("enabled")); err != nil && !os.IsNotExist(err) {
		return err
	}
	return syncBootDir(m.local("."))
}

func (m bootManager) enable() (reason string) {
	if !m.authority() {
		return "authority"
	}
	base, installed, reason := m.layout()
	if reason != "" {
		return reason
	}
	if !m.attested() {
		return "recovery"
	}
	if m.enabled() && !installed {
		return "conflict"
	}
	if err := makeBootDir(m.local("."), 0700); err != nil {
		return "files"
	}
	marked := m.enabled()
	if marked && m.launcherReady() {
		return ""
	}
	if marked && m.disable() != nil {
		return "files"
	}
	for _, name := range []string{"launch.sh", "worker.sh", "disable.sh"} {
		data, err := bootScripts.ReadFile("autostart/" + name)
		if err != nil || bootWrite(m.local(name), bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n")), 0700, true) != nil {
			return "files"
		}
	}
	if !installed {
		_, info, err := trustedRead(m.startup)
		if err != nil {
			return "files"
		}
		mode := info.Mode().Perm()
		const prefix = "#!/bin/bash\n"
		newStartup := append([]byte(prefix+managedCall), base[len(prefix):]...)
		hookBefore, _, err := trustedRead(m.hook)
		if err != nil && !os.IsNotExist(err) {
			return "shared"
		}
		defer func() {
			if reason == "" {
				return
			}
			if m.disable() != nil {
				reason = "rollback"
			}
			now, _, _ := trustedRead(m.startup)
			if bytes.Equal(now, newStartup) {
				if bootReplace(m.startup, base, mode, true, &newStartup) != nil {
					reason = "rollback"
					return
				}
				now = base
			}
			if hookBefore == nil && bytes.Equal(now, base) {
				hook, _, err := trustedRead(m.hook)
				if err == nil && string(hook) == ownedHook &&
					(os.Remove(m.hook) != nil || syncBootDir(filepath.Dir(m.hook)) != nil) {
					reason = "rollback"
				}
			}
		}()
		if existing, _, err := trustedRead(m.local("wlan.original")); err == nil && !bytes.Equal(existing, base) {
			return "conflict"
		}
		if err := bootWrite(m.local("wlan.original"), base, 0600, false); err != nil {
			return "files"
		}
		if err := makeBootDir(filepath.Dir(filepath.Dir(m.hook)), 0755); err != nil {
			return "files"
		}
		if err := makeBootDir(filepath.Dir(m.hook), 0755); err != nil {
			return "files"
		}
		if err := bootReplace(m.hook, []byte(ownedHook), 0755, true, &hookBefore); err != nil {
			return "files"
		}
		if err = bootReplace(m.startup, newStartup, mode, true, &base); err != nil {
			return "files"
		}
	}
	if _, installed, _ = m.layout(); !installed {
		return "conflict"
	}
	if err := bootWrite(m.local("enabled"), nil, 0600, false); err != nil {
		if m.enabled() && m.disable() != nil {
			return "rollback"
		}
		return "files"
	}
	return ""
}

func (m bootManager) launcherReady() bool {
	for _, name := range []string{"launch.sh", "worker.sh", "disable.sh"} {
		want, err := bootScripts.ReadFile("autostart/" + name)
		got, info, readErr := trustedRead(m.local(name))
		if err != nil || readErr != nil || info.Mode().Perm() != 0700 ||
			!bytes.Equal(got, bytes.ReplaceAll(want, []byte("\r\n"), []byte("\n"))) {
			return false
		}
	}
	return true
}

func (m bootManager) detach() string {
	if err := m.disable(); err != nil {
		return "files"
	}
	base, installed, reason := m.layout()
	if reason != "" {
		return reason
	}
	if installed {
		live, info, err := trustedRead(m.startup)
		const prefix = "#!/bin/bash\n"
		want := append([]byte(prefix+managedCall), base[len(prefix):]...)
		if err != nil || !bytes.Equal(live, want) || bootReplace(m.startup, base, info.Mode().Perm(), true, &want) != nil {
			return "files"
		}
	}
	hook, _, err := trustedRead(m.hook)
	if err == nil && string(hook) == ownedHook {
		if os.Remove(m.hook) != nil || syncBootDir(filepath.Dir(m.hook)) != nil {
			return "files"
		}
	}
	for _, name := range []string{"launch.sh", "worker.sh", "disable.sh", "wlan.original"} {
		if err := os.Remove(m.local(name)); err != nil && !os.IsNotExist(err) {
			return "files"
		}
	}
	if err := os.Remove(m.local(".")); err != nil && !os.IsNotExist(err) {
		return "files"
	}
	return ""
}

func isBootRequest(id string) bool {
	_, err := hex.DecodeString(id)
	return len(id) == 16 && err == nil
}

func bootOperation() (id, result, reason string) {
	data, _, _ := trustedRead(bootOpPath)
	fields := strings.Fields(string(data))
	if len(fields) == 3 && isBootRequest(fields[0]) {
		return fields[0], fields[1], fields[2]
	}
	return "-", "idle", "-"
}

func (m bootManager) status() {
	state, action, reason := "new", "enable", "-"
	_, attached, problem := m.layout()
	if problem != "" {
		state, action, reason = "blocked", "none", problem
	} else if attached {
		state = "off"
	} else if !m.attested() {
		state, action, reason = "new", "none", "recovery"
	}
	if action == "enable" && !m.authority() {
		state, action, reason = "blocked", "none", "authority"
	}
	if m.enabled() {
		action = "disable"
		if attached && m.authority() && m.launcherReady() {
			state, reason = "on", "-"
		} else {
			state, reason = "blocked", "authority"
		}
	}
	if os.Geteuid() != 0 {
		action = "none"
		if reason == "-" {
			reason = "authority"
		}
	}
	outcome := "idle"
	if data, _, err := trustedRead(bootResult); err == nil {
		switch value := strings.TrimSpace(string(data)); value {
		case "queued", "waiting", "ready", "failed":
			outcome = value
		}
	}
	id, result, detail := bootOperation()
	fmt.Printf("AUTOSTART %s %s %s %s %s %s %s\n", state, outcome, action, reason, id, result, detail)
}

func bootCLI(command string, args []string) int {
	m := bootManager{bootRoot, wlanStartup, wlanHook, wlanRootAuthorized}
	if command == "status" && len(args) == 0 {
		m.status()
		return 0
	}
	if command == "boot-allowed" && len(args) == 0 {
		if os.Geteuid() == 0 && m.enabled() && m.authority() && m.launcherReady() {
			if _, installed, _ := m.layout(); installed {
				return 0
			}
		}
		return 3
	}
	if os.Geteuid() != 0 {
		fmt.Println("BOOT_NOT_APPLIED authority")
		return 3
	}
	if (command == "enable" || command == "disable") && len(args) == 0 {
		var random [8]byte
		if _, err := rand.Read(random[:]); err != nil {
			return 3
		}
		id := hex.EncodeToString(random[:])
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "/usr/bin/systemd-run", "--no-block", "--unit="+bootOpUnit,
			"--property=Type=oneshot", "--property=TimeoutStartSec=45s", "--property=Restart=no",
			filepath.Join(bootRoot, "light-receiver"), "-autostart", "apply-"+command, id)
		if err := cmd.Run(); err != nil {
			fmt.Println("BOOT_NOT_APPLIED busy")
			return 3
		}
		fmt.Println("BOOT_QUEUED", id)
		return 0
	}
	locked, err := controlLock()
	if err != nil {
		if len(args) == 1 && isBootRequest(args[0]) && (command == "apply-enable" || command == "apply-disable") {
			_ = bootWrite(bootOpPath, []byte(args[0]+" failed busy\n"), 0644, false)
			return 0
		}
		fmt.Println("BOOT_NOT_APPLIED busy")
		return 3
	}
	defer locked()
	switch command {
	case "install-existing":
		if len(args) != 0 {
			return 2
		}
		receipt, reason := m.enableExisting()
		if reason != "" {
			fmt.Println("BOOT_NOT_APPLIED", reason)
			return 3
		}
		fmt.Println(receipt)
	case "confirm-recovery":
		if len(args) != 0 || bootWrite(filepath.Join(bootRoot, "autostart-recovery"), []byte("LOCAL_RECOVERY_VERIFIED\n"), 0600, false) != nil {
			return 3
		}
		fmt.Println("BOOT_RECOVERY_RECORDED")
	case "apply-enable", "apply-disable":
		if len(args) != 1 || !isBootRequest(args[0]) {
			return 2
		}
		if bootWrite(bootOpPath, []byte(args[0]+" pending -\n"), 0644, false) != nil {
			return 3
		}
		reason := ""
		if command == "apply-enable" {
			reason = m.enable()
		} else {
			if m.disable() != nil {
				reason = "files"
			} else {
				// Wake a still-waiting bootstrap. The marker is the
				// persistent decision and the main service is independent.
				ctx, cancel := context.WithTimeout(context.Background(), time.Second)
				_ = exec.CommandContext(ctx, "/bin/systemctl", "--no-block", "stop",
					"id6x-traffic-v1-bootstrap.service").Run()
				cancel()
			}
		}
		result := "saved -"
		if reason != "" {
			result = "failed " + reason
		}
		if bootWrite(bootOpPath, []byte(args[0]+" "+result+"\n"), 0644, false) != nil {
			return 3
		}
	case "detach":
		if len(args) != 0 {
			return 2
		}
		if reason := m.detach(); reason != "" {
			fmt.Println("BOOT_NOT_APPLIED", reason)
			return 3
		}
		fmt.Println("BOOT_DETACHED")
	default:
		return 2
	}
	return 0
}
