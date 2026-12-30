package gameserver

import "net"

// localAddress is this PC's address on its own network. The server can't use 127.0.0.1: it never answers there.
func localAddress() string {
	var route net.IP
	if c, err := net.Dial("udp4", "192.0.2.1:9"); err == nil { // sends nothing, only asks Windows which address it would use
		route = c.LocalAddr().(*net.UDPAddr).IP
		c.Close()
	}
	var all []net.IP
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok {
			all = append(all, n.IP)
		}
	}
	return chooseAddress(route, all)
}

func chooseAddress(route net.IP, all []net.IP) string {
	all = append([]net.IP{route}, all...)
	for _, ok := range []func(net.IP) bool{net.IP.IsPrivate, net.IP.IsGlobalUnicast, net.IP.IsLinkLocalUnicast} {
		for _, ip := range all {
			if ip.To4() != nil && ok(ip) {
				return ip.String()
			}
		}
	}
	return "127.0.0.1"
}
