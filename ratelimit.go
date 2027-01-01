package main

import (
	"context"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/fiatjaf/khatru"
	"github.com/nbd-wtf/go-nostr"
)

// Limites por IP do modo servidor. Valores folgados: uma casa com vários aparelhos
// atrás do mesmo IP não pode ser barrada no uso normal.
const (
	maxConnsPerIP    = 50  // conexões simultâneas
	connRatePerMin   = 30  // conexões novas por minuto (sustentado)
	connBurst        = 30  // rajada de conexões novas
	eventRatePerMin  = 60  // eventos (EVENT) por minuto
	eventBurst       = 60  // rajada de eventos
	filterRatePerMin = 300 // filtros (REQ, COUNT, NEG-OPEN) por minuto
	filterBurst      = 100 // rajada de filtros
)

// IPv6 é limitado pelo bloco /64 inteiro: um cliente costuma ter um /64 e, se cada
// endereço tivesse balde próprio, bastaria girar de endereço para fugir do limite.

// bucket é um token bucket simples: enche rate tokens/segundo até burst.
type bucket struct {
	tokens float64
	last   time.Time
}

type ipState struct {
	conns   int
	conn    bucket
	event   bucket
	filter  bucket
	touched time.Time
}

type ipLimiter struct {
	mu      sync.Mutex
	ips     map[string]*ipState
	exempt  map[string]bool
	trustCF bool
}

// setupRateLimit liga os limites por IP no relay (modo servidor).
//
//	NEXUS_GO_RATELIMIT=0          desliga tudo
//	NEXUS_GO_RATELIMIT_EXEMPT=ip,ip  IPs sem limite (ex.: espelho que alimenta o relay)
//	NEXUS_GO_TRUST_CF=1           usa o cabeçalho CF-Connecting-IP (só quando a conexão
//	                              chega pelo loopback, ex.: cloudflared local)
func setupRateLimit(relay *khatru.Relay) bool {
	if os.Getenv("NEXUS_GO_RATELIMIT") == "0" {
		return false
	}
	l := &ipLimiter{
		ips:     make(map[string]*ipState),
		exempt:  make(map[string]bool),
		trustCF: os.Getenv("NEXUS_GO_TRUST_CF") == "1",
	}
	for _, ip := range strings.Split(os.Getenv("NEXUS_GO_RATELIMIT_EXEMPT"), ",") {
		if p := net.ParseIP(strings.TrimSpace(ip)); p != nil {
			l.exempt[p.String()] = true // forma canônica (IPv6 maiúsculo/expandido também casa)
		}
	}

	relay.RejectConnection = append(relay.RejectConnection, func(r *http.Request) bool {
		ip := l.clientIP(r)
		if l.exempt[ip] {
			return false
		}
		l.mu.Lock()
		defer l.mu.Unlock()
		st := l.state(ip)
		if st.conns >= maxConnsPerIP {
			return true
		}
		return !take(&st.conn, connRatePerMin, connBurst)
	})
	relay.OnConnect = append(relay.OnConnect, func(ctx context.Context) {
		if ip := l.ctxIP(ctx); ip != "" && !l.exempt[ip] {
			l.mu.Lock()
			l.state(ip).conns++
			l.mu.Unlock()
		}
	})
	relay.OnDisconnect = append(relay.OnDisconnect, func(ctx context.Context) {
		if ip := l.ctxIP(ctx); ip != "" && !l.exempt[ip] {
			l.mu.Lock()
			if st := l.ips[limitKey(ip)]; st != nil && st.conns > 0 {
				st.conns--
			}
			l.mu.Unlock()
		}
	})
	relay.RejectEvent = append(relay.RejectEvent, func(ctx context.Context, _ *nostr.Event) (bool, string) {
		if !l.allow(ctx, func(st *ipState) bool { return take(&st.event, eventRatePerMin, eventBurst) }) {
			return true, "rate-limited: slow down"
		}
		return false, ""
	})
	rejectFilter := func(ctx context.Context, _ nostr.Filter) (bool, string) {
		if !l.allow(ctx, func(st *ipState) bool { return take(&st.filter, filterRatePerMin, filterBurst) }) {
			return true, "rate-limited: slow down"
		}
		return false, ""
	}
	relay.RejectFilter = append(relay.RejectFilter, rejectFilter)
	relay.RejectCountFilter = append(relay.RejectCountFilter, rejectFilter) // COUNT (NIP-45) tem gancho próprio

	go l.sweep()
	return true
}

// allow aplica um limite ao IP da conexão. Chamadas internas (sem conexão) passam.
func (l *ipLimiter) allow(ctx context.Context, fn func(*ipState) bool) bool {
	ip := l.ctxIP(ctx)
	if ip == "" || l.exempt[ip] {
		return true
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return fn(l.state(ip))
}

// limitKey: IPv4 = o próprio IP; IPv6 = o bloco /64.
func limitKey(ip string) string {
	p := net.ParseIP(ip)
	if p == nil || p.To4() != nil {
		return ip
	}
	return p.Mask(net.CIDRMask(64, 128)).String() + "/64"
}

// state devolve (criando se preciso) o estado do IP (IPv6: do /64). Chamar com l.mu travado.
func (l *ipLimiter) state(ip string) *ipState {
	ip = limitKey(ip)
	st := l.ips[ip]
	if st == nil {
		now := time.Now()
		st = &ipState{
			conn:   bucket{tokens: connBurst, last: now},
			event:  bucket{tokens: eventBurst, last: now},
			filter: bucket{tokens: filterBurst, last: now},
		}
		l.ips[ip] = st
	}
	st.touched = time.Now()
	return st
}

// take consome 1 token do balde; false = sem token (limite estourado).
func take(b *bucket, perMin, burst float64) bool {
	now := time.Now()
	b.tokens += now.Sub(b.last).Seconds() * perMin / 60
	if b.tokens > burst {
		b.tokens = burst
	}
	b.last = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

// sweep remove IPs sem conexão e parados há 10 min (evita o mapa crescer sem fim).
func (l *ipLimiter) sweep() {
	for range time.Tick(time.Minute) {
		cut := time.Now().Add(-10 * time.Minute)
		l.mu.Lock()
		for ip, st := range l.ips {
			if st.conns == 0 && st.touched.Before(cut) {
				delete(l.ips, ip)
			}
		}
		l.mu.Unlock()
	}
}

func (l *ipLimiter) ctxIP(ctx context.Context) string {
	if conn := khatru.GetConnection(ctx); conn != nil && conn.Request != nil {
		return l.clientIP(conn.Request)
	}
	return ""
}

// clientIP: cabeçalhos de proxy só valem quando a conexão vem do loopback (proxy local).
// Nunca o 1º valor do X-Forwarded-For, que o cliente pode forjar — usa o último,
// que é o que o proxy local acrescentou.
func (l *ipLimiter) clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return host
	}
	if !ip.IsLoopback() {
		return ip.String()
	}
	if l.trustCF {
		if cf := net.ParseIP(strings.TrimSpace(r.Header.Get("CF-Connecting-IP"))); cf != nil {
			return cf.String()
		}
	}
	// Junta todas as linhas do cabeçalho: alguns proxies acrescentam uma linha nova
	// em vez de emendar na existente, e a 1ª linha pode ser forjada pelo cliente.
	if xff := strings.Join(r.Header.Values("X-Forwarded-For"), ","); xff != "" {
		parts := strings.Split(xff, ",")
		if last := net.ParseIP(strings.TrimSpace(parts[len(parts)-1])); last != nil {
			return last.String()
		}
	}
	return ip.String()
}
