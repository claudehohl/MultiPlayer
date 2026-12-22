package peer

import (
	"encoding/binary"
	"errors"
	"net"
	"os"
	"strings"
	"syscall"
)

// The kernel's own lists of addresses and routes, over netlink. This file is
// for Android too, and Android is why it does not use package net or
// /proc/net/route: apps may not read the latter, and may be refused what
// package net does first - bind the netlink socket, and list the links
// (RTM_GETLINK). A dump of addresses or routes needs neither.

// netlinkDump asks for a list and returns its messages.
func netlinkDump(what uint16) ([]syscall.NetlinkMessage, error) {
	s, err := syscall.Socket(syscall.AF_NETLINK, syscall.SOCK_RAW|syscall.SOCK_CLOEXEC, syscall.NETLINK_ROUTE)
	if err != nil {
		return nil, os.NewSyscallError("netlink socket", err)
	}
	defer syscall.Close(s)
	// The kernel answers at once; this only keeps a surprise from hanging
	// the discovery.
	syscall.SetsockoptTimeval(s, syscall.SOL_SOCKET, syscall.SO_RCVTIMEO, &syscall.Timeval{Sec: 1})

	req := make([]byte, syscall.NLMSG_HDRLEN+4) // header, struct rtgenmsg, padding
	binary.NativeEndian.PutUint32(req[0:], uint32(len(req)))
	binary.NativeEndian.PutUint16(req[4:], what)
	binary.NativeEndian.PutUint16(req[6:], syscall.NLM_F_REQUEST|syscall.NLM_F_DUMP)
	binary.NativeEndian.PutUint32(req[8:], 1) // sequence number
	req[syscall.NLMSG_HDRLEN] = syscall.AF_INET
	if err := syscall.Sendto(s, req, 0, &syscall.SockaddrNetlink{Family: syscall.AF_NETLINK}); err != nil {
		return nil, os.NewSyscallError("netlink request", err)
	}
	var out []syscall.NetlinkMessage
	for {
		// A buffer of its own for every read: the messages point into it.
		buf := make([]byte, 1<<16)
		n, _, err := syscall.Recvfrom(s, buf, 0)
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if err != nil {
			return nil, os.NewSyscallError("netlink answer", err)
		}
		msgs, err := syscall.ParseNetlinkMessage(buf[:n])
		if err != nil {
			return nil, os.NewSyscallError("netlink answer", err)
		}
		for _, m := range msgs {
			switch m.Header.Type {
			case syscall.NLMSG_DONE:
				return out, nil
			case syscall.NLMSG_ERROR:
				if len(m.Data) >= 4 {
					if e := -int32(binary.NativeEndian.Uint32(m.Data)); e != 0 {
						return nil, os.NewSyscallError("netlink", syscall.Errno(e))
					}
				}
				return nil, errors.New("netlink: refused")
			}
			out = append(out, m)
		}
	}
}

// addrInterfaces are the interfaces that have an IPv4 address, with name and
// index only: that is all multicast needs.
func addrInterfaces(msgs []syscall.NetlinkMessage) []net.Interface {
	var out []net.Interface
	seen := map[int]bool{}
	for _, m := range msgs {
		if m.Header.Type != syscall.RTM_NEWADDR || len(m.Data) < syscall.SizeofIfAddrmsg {
			continue
		}
		index := int(binary.NativeEndian.Uint32(m.Data[4:]))
		attrs, err := syscall.ParseNetlinkRouteAttr(&m)
		if err != nil || seen[index] {
			continue
		}
		for _, a := range attrs {
			if a.Attr.Type == syscall.IFA_LABEL {
				// "eth0:1" is a second address of eth0.
				name, _, _ := strings.Cut(strings.TrimRight(string(a.Value), "\x00"), ":")
				out = append(out, net.Interface{Index: index, Name: name})
				seen[index] = true
			}
		}
	}
	return out
}

// defaultRoutes are the gateways among the routes. Android keeps a table per
// network, and the dump has them all.
func defaultRoutes(msgs []syscall.NetlinkMessage, names map[int]string) []gateway {
	var out []gateway
	for _, m := range msgs {
		if m.Header.Type != syscall.RTM_NEWROUTE || len(m.Data) < syscall.SizeofRtMsg {
			continue
		}
		if m.Data[1] != 0 { // rtm_dst_len: not a default route
			continue
		}
		attrs, err := syscall.ParseNetlinkRouteAttr(&m)
		if err != nil {
			continue
		}
		var g gateway
		for _, a := range attrs {
			switch {
			case a.Attr.Type == syscall.RTA_GATEWAY && len(a.Value) == net.IPv4len:
				g.IP = net.IP(a.Value)
			case a.Attr.Type == syscall.RTA_OIF && len(a.Value) == 4:
				g.Iface = names[int(binary.NativeEndian.Uint32(a.Value))]
			}
		}
		if g.IP != nil {
			out = append(out, g)
		}
	}
	return out
}

func systemGateways() ([]gateway, error) {
	addrs, err := netlinkDump(syscall.RTM_GETADDR)
	if err != nil {
		return nil, err
	}
	names := map[int]string{}
	for _, ifi := range addrInterfaces(addrs) {
		names[ifi.Index] = ifi.Name
	}
	routes, err := netlinkDump(syscall.RTM_GETROUTE)
	if err != nil {
		return nil, err
	}
	out := defaultRoutes(routes, names)
	for i := range out {
		// Refused on some Androids, where askable goes by the name.
		if ifi, err := net.InterfaceByName(out[i].Iface); err == nil {
			out[i].Tunnel = ifi.Flags&net.FlagPointToPoint != 0
		}
	}
	return out, nil
}

// systemInterfaces stands in for net.Interfaces where that is refused. The
// flags are not known, so what cannot carry the beacon is told by its name:
// the loopback, the mobile network (rmnet on Qualcomm, ccmni on MediaTek),
// tunnels.
func systemInterfaces() ([]net.Interface, error) {
	msgs, err := netlinkDump(syscall.RTM_GETADDR)
	if err != nil {
		return nil, err
	}
	var out []net.Interface
	for _, ifi := range addrInterfaces(msgs) {
		if !noBeacon(ifi.Name) {
			out = append(out, ifi)
		}
	}
	return out, nil
}

func noBeacon(name string) bool {
	if name == "lo" {
		return true
	}
	for _, p := range []string{"rmnet", "r_rmnet", "v4-", "ccmni", "pdp", "tun", "ppp", "ipsec", "dummy"} {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}
