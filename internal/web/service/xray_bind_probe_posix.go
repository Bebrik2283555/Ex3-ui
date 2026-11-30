//go:build !windows

package service

import (
	"errors"
	"syscall"
)

func isBindAddrInUse(err error) bool {
	return errors.Is(err, syscall.EADDRINUSE)
}

func isBindAddrNotAvail(err error) bool {
	return errors.Is(err, syscall.EADDRNOTAVAIL)
}

func isBindPermDenied(err error) bool {
	return errors.Is(err, syscall.EACCES)
}
