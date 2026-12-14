package discover

import (
	"context"
	"net"
	"testing"
	"time"
)

func TestBeaconFindsTheHub(t *testing.T) {
	ln, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	got := make(chan string, 4)
	go listen(ctx, ln, "hub123", func(u string) { got <- u })
	go announce(ctx, ln.LocalAddr().String(), "other", 7340, 50*time.Millisecond) // another cluster
	go announce(ctx, ln.LocalAddr().String(), "hub123", 7340, 50*time.Millisecond)
	select {
	case u := <-got:
		if u != "https://127.0.0.1:7340" {
			t.Fatalf("got %q", u)
		}
	case <-ctx.Done():
		t.Fatal("no beacon heard")
	}
}

func TestJunkIsIgnored(t *testing.T) {
	if _, _, ok := parse([]byte("DCN1 hub123 notaport")); ok {
		t.Fatal("bad port accepted")
	}
	if id, port, ok := parse([]byte("DCN1 hub123 7340")); !ok || id != "hub123" || port != 7340 {
		t.Fatal("good beacon rejected")
	}
}
