// Smoke test do spike: publica um EVENT assinado e lê de volta via REQ.
// Prova ponta a ponta que o Nexus-Go aceita escrita e serve leitura.
package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/nbd-wtf/go-nostr"
)

func main() {
	url := os.Getenv("NEXUS_GO_URL")
	if url == "" {
		url = "ws://127.0.0.1:7778"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	sk := nostr.GeneratePrivateKey()
	pk, err := nostr.GetPublicKey(sk)
	if err != nil {
		fail("GetPublicKey", err)
	}

	ev := nostr.Event{
		PubKey:    pk,
		CreatedAt: nostr.Now(),
		Kind:      1,
		Tags:      nostr.Tags{nostr.Tag{"t", "nexus-go-spike"}},
		Content:   "smoke test do Nexus-Go — " + time.Now().Format(time.RFC3339),
	}
	if err := ev.Sign(sk); err != nil {
		fail("Sign", err)
	}
	fmt.Println("evento assinado id:", ev.ID)

	r, err := nostr.RelayConnect(ctx, url)
	if err != nil {
		fail("RelayConnect", err)
	}
	defer r.Close()

	if err := r.Publish(ctx, ev); err != nil {
		fail("Publish", err)
	}
	fmt.Println("PUBLISH ok")

	filters := nostr.Filters{{
		Kinds:   []int{1},
		Authors: []string{pk},
		Limit:   10,
	}}
	sub, err := r.Subscribe(ctx, filters)
	if err != nil {
		fail("Subscribe", err)
	}

	got := 0
	found := false
	for {
		select {
		case e, ok := <-sub.Events:
			if !ok {
				report(got, found)
			}
			got++
			if e.ID == ev.ID {
				found = true
			}
		case <-sub.EndOfStoredEvents:
			report(got, found)
		case <-ctx.Done():
			fmt.Println("TIMEOUT")
			report(got, found)
		}
	}
}

func report(got int, found bool) {
	fmt.Printf("REQ retornou %d evento(s); evento publicado veio de volta: %v\n", got, found)
	if found {
		fmt.Println("SMOKE OK ✅ — EVENT gravado e REQ serviu de volta")
		os.Exit(0)
	}
	fmt.Println("SMOKE FALHOU ❌ — evento não voltou")
	os.Exit(1)
}

func fail(step string, err error) {
	fmt.Printf("FALHA em %s: %v\n", step, err)
	os.Exit(1)
}
