// Benchmark honesto Nexus-Go vs strfry (Fase 0, pergunta de veto #1).
// Mede latência de REQ (frio + quente, p50/p95/p99) e throughput de escrita.
// Roda IGUAL contra os dois relays na mesma máquina, mesmo banco.
//
// Uso:
//   BENCH_URL=ws://127.0.0.1:7778 BENCH_LABEL=nexus-go ./bench-bin
//   BENCH_URL=ws://127.0.0.1:7777 BENCH_LABEL=strfry   ./bench-bin
// Opções: BENCH_WARM (repetições quentes por filtro, default 8),
//         BENCH_WRITE (nº de eventos no teste de escrita, default 2000; 0 = pula).
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"sort"
	"strconv"
	"time"

	"github.com/nbd-wtf/go-nostr"
)

type filterCase struct {
	name string
	f    nostr.Filter
}

type queryResult struct {
	Name      string  `json:"name"`
	ColdMs    float64 `json:"cold_ms"`
	WarmP50Ms float64 `json:"warm_p50_ms"`
	WarmP95Ms float64 `json:"warm_p95_ms"`
	WarmP99Ms float64 `json:"warm_p99_ms"`
	Events    int     `json:"events"`
}

type report struct {
	Label       string        `json:"label"`
	URL         string        `json:"url"`
	Queries     []queryResult `json:"queries"`
	WriteEvents int           `json:"write_events"`
	WriteSecs   float64       `json:"write_secs"`
	WriteRate   float64       `json:"write_rate_evps"`
	WriteP50Ms  float64       `json:"write_p50_ms"`
	WriteP99Ms  float64       `json:"write_p99_ms"`
}

func envInt(k string, def int) int {
	if v := os.Getenv(k); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

func main() {
	url := os.Getenv("BENCH_URL")
	if url == "" {
		url = "ws://127.0.0.1:7778"
	}
	label := os.Getenv("BENCH_LABEL")
	if label == "" {
		label = url
	}
	warm := envInt("BENCH_WARM", 8)
	writeN := envInt("BENCH_WRITE", 2000)

	ctx := context.Background()
	r, err := nostr.RelayConnect(ctx, url)
	if err != nil {
		fmt.Fprintf(os.Stderr, "FALHA ao conectar %s: %v\n", url, err)
		os.Exit(1)
	}
	defer r.Close()

	// Descobre autores reais pra montar filtros por autor com dados de verdade.
	authors := probeAuthors(ctx, r, 20)

	cases := []filterCase{
		{"kind1_limit500", nostr.Filter{Kinds: []int{1}, Limit: 500}},
		{"kind0_limit500", nostr.Filter{Kinds: []int{0}, Limit: 500}},
		{"kind7_limit1000", nostr.Filter{Kinds: []int{7}, Limit: 1000}},
		{"kind1_since24h", nostr.Filter{Kinds: []int{1}, Since: ptrTime(time.Now().Add(-24 * time.Hour)), Limit: 1000}},
		{"allkinds_limit1000", nostr.Filter{Limit: 1000}},
	}
	if len(authors) > 0 {
		cases = append(cases,
			filterCase{"byauthor_limit500", nostr.Filter{Authors: authors[:min(5, len(authors))], Limit: 500}},
			filterCase{"author_kind1", nostr.Filter{Authors: authors[:min(5, len(authors))], Kinds: []int{1}, Limit: 500}},
		)
	}

	rep := report{Label: label, URL: url}
	fmt.Fprintf(os.Stderr, "\n=== BENCH %s (%s) — warm=%d ===\n", label, url, warm)

	for _, c := range cases {
		cold, n := timeQuery(ctx, r, c.f)
		warmDurs := make([]float64, 0, warm)
		for i := 0; i < warm; i++ {
			d, _ := timeQuery(ctx, r, c.f)
			warmDurs = append(warmDurs, d)
		}
		qr := queryResult{
			Name:      c.name,
			ColdMs:    cold,
			WarmP50Ms: pct(warmDurs, 50),
			WarmP95Ms: pct(warmDurs, 95),
			WarmP99Ms: pct(warmDurs, 99),
			Events:    n,
		}
		rep.Queries = append(rep.Queries, qr)
		fmt.Fprintf(os.Stderr, "  %-20s cold=%7.1fms  p50=%6.1f  p95=%6.1f  p99=%6.1f  (%d ev)\n",
			qr.Name, qr.ColdMs, qr.WarmP50Ms, qr.WarmP95Ms, qr.WarmP99Ms, qr.Events)
	}

	if writeN > 0 {
		rep.WriteEvents, rep.WriteSecs, rep.WriteRate, rep.WriteP50Ms, rep.WriteP99Ms = benchWrite(ctx, r, writeN)
		fmt.Fprintf(os.Stderr, "  WRITE %d ev em %.1fs = %.0f ev/s (p50=%.2fms p99=%.2fms)\n",
			rep.WriteEvents, rep.WriteSecs, rep.WriteRate, rep.WriteP50Ms, rep.WriteP99Ms)
	}

	out, _ := json.Marshal(rep)
	fmt.Println(string(out))
}

// timeQuery mede Subscribe→EOSE e conta eventos.
func timeQuery(ctx context.Context, r *nostr.Relay, f nostr.Filter) (float64, int) {
	c, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	start := time.Now()
	sub, err := r.Subscribe(c, nostr.Filters{f})
	if err != nil {
		return math.NaN(), 0
	}
	defer sub.Unsub()
	n := 0
	for {
		select {
		case _, ok := <-sub.Events:
			if !ok {
				return ms(time.Since(start)), n
			}
			n++
		case <-sub.EndOfStoredEvents:
			return ms(time.Since(start)), n
		case <-c.Done():
			return ms(time.Since(start)), n
		}
	}
}

func probeAuthors(ctx context.Context, r *nostr.Relay, limit int) []string {
	c, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	sub, err := r.Subscribe(c, nostr.Filters{{Kinds: []int{1}, Limit: limit}})
	if err != nil {
		return nil
	}
	defer sub.Unsub()
	seen := map[string]bool{}
	var out []string
	for {
		select {
		case ev, ok := <-sub.Events:
			if !ok {
				return out
			}
			if ev != nil && !seen[ev.PubKey] {
				seen[ev.PubKey] = true
				out = append(out, ev.PubKey)
			}
		case <-sub.EndOfStoredEvents:
			return out
		case <-c.Done():
			return out
		}
	}
}

// benchWrite publica writeN eventos assinados com concorrência BENCH_WRITE_CONC
// (default 1 = sequencial, latência-bound; >1 = throughput real do motor sob carga).
func benchWrite(ctx context.Context, r *nostr.Relay, writeN int) (int, float64, float64, float64, float64) {
	conc := envInt("BENCH_WRITE_CONC", 1)
	if conc < 1 {
		conc = 1
	}
	sk := nostr.GeneratePrivateKey()
	pk, _ := nostr.GetPublicKey(sk)

	// pré-assina tudo pra não misturar custo de schnorr no tempo de escrita
	evs := make([]nostr.Event, 0, writeN)
	for i := 0; i < writeN; i++ {
		ev := nostr.Event{
			PubKey:    pk,
			CreatedAt: nostr.Now(),
			Kind:      1,
			Tags:      nostr.Tags{nostr.Tag{"t", "nexus-bench"}},
			Content:   "bench write " + strconv.Itoa(i),
		}
		if err := ev.Sign(sk); err == nil {
			evs = append(evs, ev)
		}
	}

	durs := make([]float64, len(evs))
	oks := make([]bool, len(evs))
	jobs := make(chan int)
	done := make(chan struct{})
	start := time.Now()
	for w := 0; w < conc; w++ {
		go func() {
			for i := range jobs {
				c, cancel := context.WithTimeout(ctx, 15*time.Second)
				t0 := time.Now()
				err := r.Publish(c, evs[i])
				durs[i] = ms(time.Since(t0))
				cancel()
				oks[i] = err == nil
			}
			done <- struct{}{}
		}()
	}
	for i := range evs {
		jobs <- i
	}
	close(jobs)
	for w := 0; w < conc; w++ {
		<-done
	}
	total := time.Since(start).Seconds()

	ok := 0
	dd := make([]float64, 0, len(durs))
	for i := range evs {
		if oks[i] {
			ok++
		}
		dd = append(dd, durs[i])
	}
	rate := float64(ok) / total
	return ok, total, rate, pct(dd, 50), pct(dd, 99)
}

func pct(xs []float64, p float64) float64 {
	if len(xs) == 0 {
		return math.NaN()
	}
	s := append([]float64(nil), xs...)
	sort.Float64s(s)
	idx := int(math.Ceil(p/100*float64(len(s)))) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(s) {
		idx = len(s) - 1
	}
	return s[idx]
}

func ms(d time.Duration) float64  { return float64(d.Microseconds()) / 1000.0 }
func ptrTime(t time.Time) *nostr.Timestamp {
	ts := nostr.Timestamp(t.Unix())
	return &ts
}
func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
