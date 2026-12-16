package iputils

import (
	"net"
)

// GetLocalIPv4Addresses returns a slice of local IPv4 addresses of the computer
func GetLocalIPv4Addresses() ([]string, error) {
	var ipv4Addresses []string

	interfaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}

	for _, iface := range interfaces {
		addrs, err := iface.Addrs()
		if err != nil {
			return nil, err
		}

		for _, addr := range addrs {
			ipNet, ok := addr.(*net.IPNet)
			if !ok || ipNet.IP == nil || ipNet.IP.IsLoopback() {
				continue
			}

			ip := ipNet.IP.To4()
			if ip != nil && !ip.IsLinkLocalUnicast() {
				ipv4Addresses = append(ipv4Addresses, ip.String())
			}
		}
	}

	return ipv4Addresses, nil
}

// PreferredHost returns the address other machines on the LAN use to reach this
// one: the interface of the default route, else the first non-loopback IPv4
// address, else "localhost".
func PreferredHost() string {
	conn, err := net.Dial("udp", "8.8.8.8:80")
	if err == nil {
		defer conn.Close()
		if localAddr, ok := conn.LocalAddr().(*net.UDPAddr); ok {
			ip := localAddr.IP
			if ip != nil && !ip.IsLoopback() {
				if v4 := ip.To4(); v4 != nil {
					return v4.String()
				}
				return ip.String()
			}
		}
	}

	if addrs, err := net.InterfaceAddrs(); err == nil {
		for _, addr := range addrs {
			ipNet, ok := addr.(*net.IPNet)
			if !ok || ipNet.IP == nil || ipNet.IP.IsLoopback() {
				continue
			}
			if v4 := ipNet.IP.To4(); v4 != nil {
				return v4.String()
			}
		}
	}

	return "localhost"
}
