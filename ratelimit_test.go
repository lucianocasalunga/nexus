package main

import (
	"net/http"
	"testing"
	"time"
)

func TestTakeBurstAndRefill(t *testing.T) {
	b := bucket{tokens: 3, last: time.Now()}
	for i := 0; i < 3; i++ {
		if !take(&b, 60, 3) {
			t.Fatalf("token %d deveria passar", i)
		}
	}
	if take(&b, 60, 3) {
		t.Fatal("4º token deveria ser barrado")
	}
	b.last = b.last.Add(-2 * time.Second) // 60/min = 1/s → 2 tokens
	if !take(&b, 60, 3) || !take(&b, 60, 3) {
		t.Fatal("recarga de 2s deveria dar 2 tokens")
	}
	if take(&b, 60, 3) {
		t.Fatal("sem mais tokens após a recarga")
	}
}

func TestClientIP(t *testing.T) {
	req := func(remote string, h map[string]string) *http.Request {
		r := &http.Request{RemoteAddr: remote, Header: http.Header{}}
		for k, v := range h {
			r.Header.Set(k, v)
		}
		return r
	}
	cf := &ipLimiter{trustCF: true}
	plain := &ipLimiter{}

	cases := []struct {
		name string
		l    *ipLimiter
		r    *http.Request
		want string
	}{
		{"direto ignora cabeçalhos", cf, req("203.0.113.9:5000", map[string]string{"CF-Connecting-IP": "1.1.1.1", "X-Forwarded-For": "1.1.1.1"}), "203.0.113.9"},
		{"loopback + CF confiável", cf, req("127.0.0.1:5000", map[string]string{"CF-Connecting-IP": "198.51.100.7", "X-Forwarded-For": "9.9.9.9, 198.51.100.7"}), "198.51.100.7"},
		{"loopback v4-em-v6 + CF", cf, req("[::ffff:127.0.0.1]:5000", map[string]string{"CF-Connecting-IP": "198.51.100.7"}), "198.51.100.7"},
		{"sem trustCF usa o último XFF", plain, req("127.0.0.1:5000", map[string]string{"CF-Connecting-IP": "1.1.1.1", "X-Forwarded-For": "9.9.9.9, 198.51.100.7"}), "198.51.100.7"},
		{"loopback sem cabeçalho", plain, req("127.0.0.1:5000", nil), "127.0.0.1"},
	}
	for _, c := range cases {
		if got := c.l.clientIP(c.r); got != c.want {
			t.Errorf("%s: got %s, want %s", c.name, got, c.want)
		}
	}
}

func TestLimitKeyIPv6Block(t *testing.T) {
	a := limitKey("2001:db8:1:2:aaaa::1")
	b := limitKey("2001:db8:1:2:ffff:eeee:dddd:cccc")
	c := limitKey("2001:db8:1:3::1")
	if a != b {
		t.Errorf("mesmo /64 deveria dar a mesma chave: %s vs %s", a, b)
	}
	if a == c {
		t.Errorf("/64 diferentes deveriam dar chaves diferentes: %s", a)
	}
	if k := limitKey("198.51.100.7"); k != "198.51.100.7" {
		t.Errorf("IPv4 deveria ficar igual, veio %s", k)
	}
}

func TestClientIPMultiLineXFF(t *testing.T) {
	r := &http.Request{RemoteAddr: "127.0.0.1:5000", Header: http.Header{}}
	r.Header.Add("X-Forwarded-For", "6.6.6.6")      // forjado pelo cliente
	r.Header.Add("X-Forwarded-For", "198.51.100.7") // acrescentado pelo proxy
	if got := (&ipLimiter{}).clientIP(r); got != "198.51.100.7" {
		t.Errorf("got %s, want 198.51.100.7", got)
	}
}

func TestClientIPCanonical(t *testing.T) {
	r := &http.Request{RemoteAddr: "[2001:DB8:0:0:0:0:0:1]:5000", Header: http.Header{}}
	if got := (&ipLimiter{}).clientIP(r); got != "2001:db8::1" {
		t.Errorf("got %s, want 2001:db8::1", got)
	}
}
