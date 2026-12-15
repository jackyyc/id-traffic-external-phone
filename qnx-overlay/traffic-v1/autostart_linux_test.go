package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDirectRootWlanStartupIdentity(t *testing.T) {
	const valid = "MainPID=423\nUser=root\nExecStart={ path=/bin/sh ; argv[]=/bin/sh " + wlanStartup + " ; }\n"
	if pid := directRootWlanPID(valid); pid != "423" {
		t.Fatalf("expected the directly authorized WLAN PID, got %q", pid)
	}
	for _, corrupt := range []string{
		strings.Replace(valid, "User=root", "User=sint_sec_wlanmgr", 1),
		strings.Replace(valid, "User=root\n", "", 1),
		strings.Replace(valid, "MainPID=423", "MainPID=0", 1),
		strings.Replace(valid, wlanStartup, wlanStartup+".other", 1),
	} {
		if pid := directRootWlanPID(corrupt); pid != "" {
			t.Fatalf("unexpected authorized pid %q", pid)
		}
	}
}

func bootFixture(t *testing.T, authorized func() bool) (bootManager, []byte) {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("requires an isolated root Linux environment to validate file ownership")
	}
	dir, err := os.MkdirTemp("/run", "id6x-autostart-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(dir); err != nil {
			t.Error(err)
		}
	})
	m := bootManager{
		root: filepath.Join(dir, "traffic"), startup: filepath.Join(dir, "wlan_startup.sh"),
		hook: filepath.Join(dir, "lge", "wlan", "hook.sh"), authority: authorized,
	}
	if err := os.Mkdir(m.root, 0700); err != nil {
		t.Fatal(err)
	}
	original := []byte("#!/bin/bash\n" + wlanBody)
	if err := os.WriteFile(m.startup, original, 0750); err != nil {
		t.Fatal(err)
	}
	return m, original
}

func writeRecovery(t *testing.T, m bootManager) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(m.root, "autostart-recovery"), []byte("LOCAL_RECOVERY_VERIFIED\n"), 0600); err != nil {
		t.Fatal(err)
	}
}

func expectBootFile(t *testing.T, file string, want []byte) {
	t.Helper()
	got, err := os.ReadFile(file)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("unexpected content in %s: %v", file, err)
	}
}

func TestAutostartManagedLifecycle(t *testing.T) {
	authorized := false
	m, original := bootFixture(t, func() bool { return authorized })
	if reason := m.enable(); reason != "authority" {
		t.Fatal(reason)
	}
	authorized = true
	if reason := m.enable(); reason != "recovery" {
		t.Fatal(reason)
	}
	expectBootFile(t, m.startup, original)
	writeRecovery(t, m)
	if reason := m.enable(); reason != "" || !m.enabled() || !m.launcherReady() {
		t.Fatalf("first enable: %s", reason)
	}
	managed := []byte("#!/bin/bash\n" + managedCall + wlanBody)
	expectBootFile(t, m.startup, managed)
	expectBootFile(t, m.hook, []byte(ownedHook))
	if info, err := os.Stat(m.startup); err != nil || info.Mode().Perm() != 0750 {
		t.Fatalf("original startup mode changed: %v", err)
	}
	before, _ := os.Stat(m.startup)
	if err := m.disable(); err != nil || m.enabled() {
		t.Fatalf("disable: %v", err)
	}
	if reason := m.enable(); reason != "" || !m.enabled() {
		t.Fatalf("repeat enable: %s", reason)
	}
	after, _ := os.Stat(m.startup)
	if !os.SameFile(before, after) {
		t.Fatal("marker-only changes rewrote the original startup script")
	}
	if reason := m.detach(); reason != "" {
		t.Fatal(reason)
	}
	expectBootFile(t, m.startup, original)
	if _, err := os.Lstat(m.hook); !os.IsNotExist(err) {
		t.Fatalf("owned hook still present: %v", err)
	}
}

func TestAutostartLeavesUnknownHookUntouched(t *testing.T) {
	m, original := bootFixture(t, func() bool { return true })
	writeRecovery(t, m)
	if err := os.MkdirAll(filepath.Dir(m.hook), 0755); err != nil {
		t.Fatal(err)
	}
	unknown := []byte("#!/bin/sh\nexit 0\n")
	if err := os.WriteFile(m.hook, unknown, 0755); err != nil {
		t.Fatal(err)
	}
	if reason := m.enable(); reason != "shared" || m.enabled() {
		t.Fatal(reason)
	}
	expectBootFile(t, m.startup, original)
	expectBootFile(t, m.hook, unknown)
}

func TestInstallEnablesExistingAutostartMarkerOnly(t *testing.T) {
	authorized := true
	m, original := bootFixture(t, func() bool { return authorized })
	if receipt, reason := m.enableExisting(); receipt != "" || reason != "files" {
		t.Fatalf("fresh install without boot directory: %q %q", receipt, reason)
	}
	if err := os.Mkdir(m.local("."), 0700); err != nil {
		t.Fatal(err)
	}
	if receipt, reason := m.enableExisting(); receipt != "" || reason != "entry" || m.enabled() {
		t.Fatalf("install without entry: %q %q", receipt, reason)
	}
	expectBootFile(t, m.startup, original)
	writeRecovery(t, m)
	if reason := m.enable(); reason != "" {
		t.Fatal(reason)
	}
	if err := m.disable(); err != nil {
		t.Fatal(err)
	}
	authorized = false
	if receipt, reason := m.enableExisting(); receipt != "" || reason != "authority" || m.enabled() {
		t.Fatalf("unverified entry: %q %q", receipt, reason)
	}
	authorized = true
	paths := []string{m.startup, m.hook, m.local("launch.sh"), m.local("worker.sh"), m.local("disable.sh")}
	before := make(map[string]os.FileInfo, len(paths))
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		before[path] = info
	}
	if receipt, reason := m.enableExisting(); receipt != "TRAFFIC_AUTOSTART_CONFIGURED" || reason != "" {
		t.Fatalf("install with retained entry: %q %q", receipt, reason)
	}
	marker := m.local("enabled")
	info, err := os.Stat(marker)
	if err != nil || info.Mode().Perm() != 0600 || !m.enabled() {
		t.Fatalf("invalid marker: %v", err)
	}
	if receipt, reason := m.enableExisting(); receipt != "TRAFFIC_AUTOSTART_RETAINED_COLD_BOOT_PENDING" || reason != "" {
		t.Fatalf("install with existing marker: %q %q", receipt, reason)
	}
	if after, err := os.Stat(marker); err != nil || !os.SameFile(info, after) {
		t.Fatalf("existing marker was replaced: %v", err)
	}
	for _, path := range paths {
		if after, err := os.Stat(path); err != nil || !os.SameFile(before[path], after) || after.ModTime() != before[path].ModTime() {
			t.Fatalf("existing entry file was modified: %s (%v)", path, err)
		}
	}
}

func TestAutostartRestoresWLANWhenMarkerCommitFails(t *testing.T) {
	m, original := bootFixture(t, func() bool { return true })
	writeRecovery(t, m)
	// A malformed pre-existing marker forces the final commit to fail.
	if err := os.MkdirAll(m.local("enabled"), 0700); err != nil {
		t.Fatal(err)
	}
	if reason := m.enable(); reason != "rollback" || m.enabled() {
		t.Fatal(reason)
	}
	expectBootFile(t, m.startup, original)
	if _, err := os.Lstat(m.hook); !os.IsNotExist(err) {
		t.Fatalf("new hook was not rolled back: %v", err)
	}
}
