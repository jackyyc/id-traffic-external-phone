package main

import (
	"errors"
	"os/exec"
)

func boundCommand(cmd *exec.Cmd) {}

func controlLock() (func(), error) {
	return nil, errors.New("control lock is available on AGL Linux")
}
