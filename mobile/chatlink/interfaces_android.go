package chatlink

/*
#include <ifaddrs.h>
#include <net/if.h>
#include <netinet/in.h>
*/
import "C"

import (
	"net"
	"unsafe"

	"tailscale.com/net/netmon"
)

func init() {
	// Android apps use the NDK's getifaddrs (API 24+) to enumerate addresses.
	// The netlink interface dump used by Go's net.Interfaces is restricted.
	netmon.RegisterInterfaceGetter(androidInterfaces)
}

func androidIP(addr *C.struct_sockaddr) net.IP {
	if addr != nil {
		switch addr.sa_family {
		case C.AF_INET:
			return C.GoBytes(unsafe.Pointer(&(*C.struct_sockaddr_in)(unsafe.Pointer(addr)).sin_addr), net.IPv4len)
		case C.AF_INET6:
			return C.GoBytes(unsafe.Pointer(&(*C.struct_sockaddr_in6)(unsafe.Pointer(addr)).sin6_addr), net.IPv6len)
		}
	}
	return nil
}

func androidInterfaces() ([]netmon.Interface, error) {
	var head *C.struct_ifaddrs
	if rc, err := C.getifaddrs(&head); rc != 0 {
		return nil, err
	}
	defer C.freeifaddrs(head)
	indices := make(map[string]int)
	var result []netmon.Interface
	for row := head; row != nil; row = row.ifa_next {
		ip, mask := androidIP(row.ifa_addr), androidIP(row.ifa_netmask)
		if ip == nil || len(mask) != len(ip) {
			continue
		}
		name := C.GoString(row.ifa_name)
		i, ok := indices[name]
		if !ok {
			var flags net.Flags
			if row.ifa_flags&C.IFF_UP != 0 {
				flags |= net.FlagUp
			}
			if row.ifa_flags&C.IFF_RUNNING != 0 {
				flags |= net.FlagRunning
			}
			if row.ifa_flags&C.IFF_LOOPBACK != 0 {
				flags |= net.FlagLoopback
			}
			if row.ifa_flags&C.IFF_MULTICAST != 0 {
				flags |= net.FlagMulticast
			}
			i = len(result)
			indices[name] = i
			result = append(result, netmon.Interface{Interface: &net.Interface{
				Name: name, Index: int(C.if_nametoindex(row.ifa_name)), Flags: flags,
			}})
		}
		result[i].AltAddrs = append(result[i].AltAddrs, &net.IPNet{IP: ip, Mask: net.IPMask(mask)})
	}
	return result, nil
}
