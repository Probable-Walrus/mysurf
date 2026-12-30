package gameserver

import (
	"net"
	"testing"
)

func TestChooseAddress(t *testing.T) {
	for _, c := range []struct {
		name, route string
		all         []string
		want        string
	}{
		{"normal", "192.168.1.20", []string{"127.0.0.1", "172.20.0.1", "192.168.1.20", "fe80::1"}, "192.168.1.20"},
		{"no internet", "", []string{"127.0.0.1", "169.254.3.4", "10.0.0.5"}, "10.0.0.5"},
		{"home address before a public one", "8.8.4.4", []string{"8.8.4.4", "192.168.0.2"}, "192.168.0.2"},
		{"only a public one", "8.8.4.4", []string{"127.0.0.1", "8.8.4.4"}, "8.8.4.4"},
		{"unplugged", "", []string{"127.0.0.1", "169.254.3.4"}, "169.254.3.4"},
		{"nothing", "", []string{"127.0.0.1", "::1"}, "127.0.0.1"},
	} {
		var all []net.IP
		for _, a := range c.all {
			all = append(all, net.ParseIP(a))
		}
		if got := chooseAddress(net.ParseIP(c.route), all); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}
