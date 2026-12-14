package auth

import (
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

func TestTokens(t *testing.T) {
	s := Secret("0123456789abcdef0123456789abcdef")
	role, id, ok := s.Check(s.NodeToken("n7f3a"))
	if !ok || role != RoleNode || id != "n7f3a" {
		t.Fatalf("node token: %v %q %q", ok, role, id)
	}
	if role, _, ok := s.Check(s.AdminToken()); !ok || role != RoleAdmin {
		t.Fatalf("admin token: %v %q", ok, role)
	}
	tok := s.NodeToken("n7f3a")
	for _, bad := range []string{"", "n.n7f3a", tok[:len(tok)-1] + "x", "n.n7f3b" + tok[len("n.n7f3a"):], Secret("other-secret-other-secret-123456").NodeToken("n7f3a")} {
		if _, _, ok := s.Check(bad); ok {
			t.Errorf("accepted bad token %q", bad)
		}
	}
}

func TestInvites(t *testing.T) {
	s := Secret("0123456789abcdef0123456789abcdef")
	code := s.NewInvite(time.Hour, t0)
	if !s.CheckInvite(code, t0.Add(59*time.Minute)) {
		t.Fatal("fresh invite refused")
	}
	if s.CheckInvite(code, t0.Add(61*time.Minute)) {
		t.Fatal("expired invite accepted")
	}
	if s.CheckInvite(code[:len(code)-2]+"aa", t0) || s.CheckInvite("9999999999."+code[11:], t0) {
		t.Fatal("tampered invite accepted")
	}
}

func TestJoinCode(t *testing.T) {
	in := Join{URLs: []string{"https://192.168.1.20:7470", "https://lab.example:7470"}, Fingerprint: "ab12", Invite: "123.xyz", HubID: "h1"}
	code := EncodeJoin(in)
	out, err := DecodeJoin("  " + code + "\n")
	if err != nil || out.Fingerprint != "ab12" || len(out.URLs) != 2 || out.Invite != "123.xyz" || out.HubID != "h1" {
		t.Fatalf("round trip: %+v %v", out, err)
	}
	if _, err := DecodeJoin("dcn1:not-base64!"); err == nil {
		t.Fatal("garbage accepted")
	}
}

func TestPhonesGetTheirOwnPassAndInvite(t *testing.T) {
	s := NewSecret()
	now := time.Unix(1_800_000_000, 0)
	if role, id, ok := s.Check(s.GuestToken("ph1")); !ok || role != RoleGuest || id != "ph1" {
		t.Fatalf("guest token: %q %q %v", role, id, ok)
	}
	if _, _, ok := s.Check("g.ph1." + s.mac("node:ph1")); ok {
		t.Fatal("a node's signature must not make a guest token")
	}
	guest, machine := s.NewGuestInvite(time.Hour, now), s.NewInvite(time.Hour, now)
	if !s.CheckGuestInvite(guest, now) || s.CheckInvite(guest, now) || s.CheckGuestInvite(machine, now) {
		t.Fatal("a phone's invite must not let a machine join, nor the other way round")
	}
	if s.CheckGuestInvite(guest, now.Add(2*time.Hour)) {
		t.Fatal("expired phone invite accepted")
	}
}
