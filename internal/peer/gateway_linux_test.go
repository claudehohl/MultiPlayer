package peer

import (
	"encoding/binary"
	"net"
	"syscall"
	"testing"
)

// attr is one netlink attribute, padded.
func attr(typ uint16, val []byte) []byte {
	b := binary.NativeEndian.AppendUint16(nil, uint16(4+len(val)))
	b = binary.NativeEndian.AppendUint16(b, typ)
	b = append(b, val...)
	for len(b)%4 != 0 {
		b = append(b, 0)
	}
	return b
}

func num(n uint32) []byte { return binary.NativeEndian.AppendUint32(nil, n) }

func message(typ uint16, fixed []byte, attrs ...[]byte) syscall.NetlinkMessage {
	for _, a := range attrs {
		fixed = append(fixed, a...)
	}
	return syscall.NetlinkMessage{Header: syscall.NlMsghdr{Type: typ}, Data: fixed}
}

func address(index uint32, label string) syscall.NetlinkMessage {
	fixed := append([]byte{syscall.AF_INET, 24, 0, 0}, num(index)...)
	return message(syscall.RTM_NEWADDR, fixed, attr(syscall.IFA_LABEL, append([]byte(label), 0)))
}

func routeTo(bits byte, gw net.IP, index uint32) syscall.NetlinkMessage {
	fixed := make([]byte, syscall.SizeofRtMsg)
	fixed[0], fixed[1] = syscall.AF_INET, bits
	attrs := [][]byte{attr(syscall.RTA_OIF, num(index))}
	if gw != nil {
		attrs = append(attrs, attr(syscall.RTA_GATEWAY, gw.To4()))
	}
	return message(syscall.RTM_NEWROUTE, fixed, attrs...)
}

func TestNetlinkLists(t *testing.T) {
	ifis := addrInterfaces([]syscall.NetlinkMessage{
		address(1, "lo"), address(20, "wlan0"), address(20, "wlan0:1"), address(31, "rmnet_data0")})
	if len(ifis) != 3 || ifis[1].Name != "wlan0" || ifis[1].Index != 20 {
		t.Fatalf("interfaces %+v", ifis)
	}
	names := map[int]string{}
	var beacon []string
	for _, i := range ifis {
		names[i.Index] = i.Name
		if !noBeacon(i.Name) {
			beacon = append(beacon, i.Name)
		}
	}
	if len(beacon) != 1 || beacon[0] != "wlan0" {
		t.Errorf("the beacon goes out on %v", beacon)
	}
	gws := defaultRoutes([]syscall.NetlinkMessage{
		routeTo(24, nil, 20),                                  // the WLAN itself
		routeTo(16, net.IPv4(192, 168, 43, 9), 20),            // a route, not the default
		routeTo(0, net.IPv4(192, 168, 43, 1), 20),             // the hotspot
		routeTo(0, net.IPv4(10, 1, 2, 3), 31),                 // the mobile network
		routeTo(0, nil, 31),                                   // a default without a gateway
		{Header: syscall.NlMsghdr{Type: 99}, Data: []byte{1}}, // something else
	}, names)
	if len(gws) != 2 || gws[0].Iface != "wlan0" || !gws[0].IP.Equal(net.IPv4(192, 168, 43, 1)) || gws[1].Iface != "rmnet_data0" {
		t.Fatalf("gateways %+v", gws)
	}
}

// The kernel's own answers are understood.
func TestNetlinkHere(t *testing.T) {
	gws, err := systemGateways()
	if err != nil {
		t.Fatal(err)
	}
	ifis, err := systemInterfaces()
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("gateways %+v, interfaces %+v", gws, ifis)
	for _, g := range gws {
		if g.Iface == "" {
			t.Errorf("gateway %v on no interface", g.IP)
		}
	}
}
