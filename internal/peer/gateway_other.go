//go:build !linux && !windows

package peer

import (
	"errors"
	"net"
)

func systemGateways() ([]gateway, error) { return nil, nil }

func systemInterfaces() ([]net.Interface, error) { return nil, errors.New("not on this system") }
