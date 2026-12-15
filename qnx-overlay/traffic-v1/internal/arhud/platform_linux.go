package arhud

import (
	"errors"
	"net"
	"os"
	"syscall"
)

func privateTarget(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || !ok || stat.Uid != 0 {
		return errors.New("HUD target must be a root-owned private regular file")
	}
	return nil
}
func checkPeer(c *net.UnixConn, pid int) error {
	raw, err := c.SyscallConn()
	if err != nil {
		return err
	}
	var check error
	err = raw.Control(func(fd uintptr) {
		u, e := syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
		if e != nil {
			check = e
		} else if int(u.Pid) != pid || u.Uid != 964 {
			check = errors.New("HUD peer identity mismatch")
		}
	})
	if err != nil {
		return err
	}
	return check
}
func producerLock() (func(), error) {
	fd, err := syscall.Open("/run/id6x-traffic-arhud.lock", syscall.O_CREAT|syscall.O_RDWR|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0600)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), "HUD producer lock")
	if err = syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, err
	}
	return func() { f.Close() }, nil
}
