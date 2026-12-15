package arhud

import (
	"errors"
	"net"
)

func privateTarget(string) error         { return errors.New("HUD output requires AGL Linux") }
func checkPeer(*net.UnixConn, int) error { return errors.New("HUD output requires AGL Linux") }
func producerLock() (func(), error)      { return nil, errors.New("HUD output requires AGL Linux") }
