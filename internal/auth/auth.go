// Package auth derives every credential of a cluster from one hub secret, so a hub that loses its
// disk (a Render restart) still recognises its machines: node token = id + HMAC(secret, id).
package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const (
	RoleNode  = "node"
	RoleAdmin = "admin"
	RoleGuest = "guest" // a phone's browser: it may only take picture strips and return them
)

type Secret []byte

// NewSecret returns 32 random bytes, hex encoded, for a new cluster.
func NewSecret() Secret {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return Secret(hex.EncodeToString(b))
}

func (s Secret) mac(msg string) string {
	m := hmac.New(sha256.New, s)
	m.Write([]byte(msg))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil)[:24])
}

func (s Secret) HubID() string { return s.mac("hub")[:12] }

func (s Secret) NodeToken(id string) string { return "n." + id + "." + s.mac("node:"+id) }

func (s Secret) GuestToken(id string) string { return "g." + id + "." + s.mac("guest:"+id) }

func (s Secret) AdminToken() string { return "a." + s.mac("admin") }

// Check returns the role and node id a token grants.
func (s Secret) Check(tok string) (role, id string, ok bool) {
	parts := strings.Split(tok, ".")
	switch {
	case len(parts) == 2 && parts[0] == "a":
		return RoleAdmin, "", hmac.Equal([]byte(parts[1]), []byte(s.mac("admin")))
	case len(parts) == 3 && parts[0] == "n" && parts[1] != "":
		if hmac.Equal([]byte(parts[2]), []byte(s.mac("node:"+parts[1]))) {
			return RoleNode, parts[1], true
		}
	case len(parts) == 3 && parts[0] == "g" && parts[1] != "":
		if hmac.Equal([]byte(parts[2]), []byte(s.mac("guest:"+parts[1]))) {
			return RoleGuest, parts[1], true
		}
	}
	return "", "", false
}

// NewInvite returns a code that lets machines join until it expires.
func (s Secret) NewInvite(ttl time.Duration, now time.Time) string {
	return s.invite("invite", ttl, now)
}

func (s Secret) CheckInvite(code string, now time.Time) bool {
	return s.checkInvite("invite", code, now)
}

// NewGuestInvite returns a code that lets phones join as guests until it expires.
func (s Secret) NewGuestInvite(ttl time.Duration, now time.Time) string {
	return s.invite("guest-invite", ttl, now)
}

func (s Secret) CheckGuestInvite(code string, now time.Time) bool {
	return s.checkInvite("guest-invite", code, now)
}

func (s Secret) invite(kind string, ttl time.Duration, now time.Time) string {
	exp := now.Add(ttl).Unix()
	return fmt.Sprintf("%d.%s", exp, s.mac(fmt.Sprintf("%s:%d", kind, exp)))
}

func (s Secret) checkInvite(kind, code string, now time.Time) bool {
	expS, sig, ok := strings.Cut(code, ".")
	exp, err := strconv.ParseInt(expS, 10, 64)
	if !ok || err != nil || now.Unix() > exp {
		return false
	}
	return hmac.Equal([]byte(sig), []byte(s.mac(fmt.Sprintf("%s:%d", kind, exp))))
}

// Join is everything a new machine needs: where the hub is, how to recognise it, and the invite.
type Join struct {
	URLs        []string `json:"u"`
	Fingerprint string   `json:"f,omitempty"` // SHA-256 of the hub's self-signed certificate; empty = public certificate
	Invite      string   `json:"i"`
	HubID       string   `json:"h"`
}

const joinPrefix = "dcn1:"

func EncodeJoin(j Join) string {
	b, _ := json.Marshal(j)
	return joinPrefix + base64.RawURLEncoding.EncodeToString(b)
}

func DecodeJoin(code string) (Join, error) {
	var j Join
	code = strings.TrimSpace(code)
	if !strings.HasPrefix(code, joinPrefix) {
		return j, errors.New("not a join code: it should start with dcn1:")
	}
	b, err := base64.RawURLEncoding.DecodeString(code[len(joinPrefix):])
	if err != nil {
		return j, errors.New("join code is damaged: copy it again")
	}
	if err := json.Unmarshal(b, &j); err != nil || len(j.URLs) == 0 || j.Invite == "" {
		return j, errors.New("join code is damaged: copy it again")
	}
	return j, nil
}
