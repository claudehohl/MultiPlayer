package peer

import (
	"errors"
	"net"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

func systemGateways() ([]gateway, error) {
	const flags = windows.GAA_FLAG_INCLUDE_GATEWAYS | windows.GAA_FLAG_SKIP_ANYCAST |
		windows.GAA_FLAG_SKIP_MULTICAST | windows.GAA_FLAG_SKIP_DNS_SERVER
	size := uint32(16 << 10)
	var buf []byte
	for {
		buf = make([]byte, size)
		err := windows.GetAdaptersAddresses(windows.AF_INET, flags, 0,
			(*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0])), &size)
		if err == nil {
			break
		}
		if errors.Is(err, windows.ERROR_NO_DATA) {
			return nil, nil // no network at all
		}
		// Too small: size now says what it takes.
		if !errors.Is(err, windows.ERROR_BUFFER_OVERFLOW) || size <= uint32(len(buf)) {
			return nil, os.NewSyscallError("GetAdaptersAddresses", err)
		}
	}
	var out []gateway
	for a := (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0])); a != nil; a = a.Next {
		if a.OperStatus != windows.IfOperStatusUp {
			continue
		}
		tunnel := a.IfType == windows.IF_TYPE_PPP || a.IfType == windows.IF_TYPE_TUNNEL
		for g := a.FirstGatewayAddress; g != nil; g = g.Next {
			if ip := g.Address.IP().To4(); ip != nil {
				// A copy: the address lies in buf.
				out = append(out, gateway{IP: net.IPv4(ip[0], ip[1], ip[2], ip[3]),
					Iface: windows.UTF16PtrToString(a.FriendlyName), Tunnel: tunnel})
			}
		}
	}
	return out, nil
}

// systemInterfaces is for Android; net.Interfaces works here.
func systemInterfaces() ([]net.Interface, error) { return nil, errors.New("not needed on Windows") }
