//go:build windows

package service

import (
	"errors"
	"syscall"

	"golang.org/x/sys/windows"
)

func isBindAddrInUse(err error) bool {
	return errors.Is(err, syscall.EADDRINUSE) || errors.Is(err, windows.WSAEADDRINUSE)
}

func isBindAddrNotAvail(err error) bool {
	return errors.Is(err, syscall.EADDRNOTAVAIL) || errors.Is(err, windows.WSAEADDRNOTAVAIL)
}

func isBindPermDenied(err error) bool {
	return errors.Is(err, syscall.EACCES) || errors.Is(err, windows.WSAEACCES)
}
