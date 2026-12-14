// Package discover lets machines on the same LAN find their hub again when its address changes
// (a laptop hub that got a new IP). The hub broadcasts "DCN1 <hub id> <port>" every few seconds;
// a node only trusts the address after the TLS pin in its join code checks out.
package discover

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"
)

const Port = 7339

func parse(b []byte) (id string, port int, ok bool) {
	f := strings.Fields(string(b))
	if len(f) != 3 || f[0] != "DCN1" {
		return "", 0, false
	}
	p, err := strconv.Atoi(f[2])
	if err != nil || p <= 0 || p > 65535 {
		return "", 0, false
	}
	return f[1], p, true
}

func announce(ctx context.Context, dest, hubID string, port int, every time.Duration) {
	c, err := net.Dial("udp4", dest)
	if err != nil {
		return
	}
	defer c.Close()
	msg := []byte(fmt.Sprintf("DCN1 %s %d", hubID, port))
	for {
		c.Write(msg)
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}

// Announce broadcasts the hub on the LAN until ctx ends.
func Announce(ctx context.Context, hubID string, port int) {
	announce(ctx, fmt.Sprintf("255.255.255.255:%d", Port), hubID, port, 5*time.Second)
}

func listen(ctx context.Context, pc net.PacketConn, hubID string, found func(url string)) {
	go func() { <-ctx.Done(); pc.Close() }()
	buf := make([]byte, 128)
	last := ""
	for {
		n, from, err := pc.ReadFrom(buf)
		if err != nil {
			return
		}
		id, port, ok := parse(buf[:n])
		ua, isUDP := from.(*net.UDPAddr)
		if !ok || id != hubID || !isUDP {
			continue
		}
		if u := "https://" + net.JoinHostPort(ua.IP.String(), strconv.Itoa(port)); u != last {
			last = u
			found(u)
		}
	}
}

// Listen calls found with the hub's address each time it is heard from a new one.
func Listen(ctx context.Context, hubID string, found func(url string)) {
	pc, err := net.ListenPacket("udp4", fmt.Sprintf(":%d", Port))
	if err != nil {
		return // another dcn on this machine (the hub itself) already listens
	}
	listen(ctx, pc, hubID, found)
}
