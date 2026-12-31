// Pacote bootstrap sincroniza os eventos do dono do relay na inicialização.
// Usa negentropy (NIP-77) para pull eficiente: só transfere o que falta,
// em vez de requesitar todos os eventos.
//
// Fluxo:
//  1. Tenta obter o kind:10002 do dono (relay list NIP-65) nos relays padrão.
//  2. Extrai os relays outbox (write) da lista.
//  3. Para cada relay, faz NegentropySync down do owner pubkey.
//  4. Loga progresso; erros são não-fatais.
package bootstrap

import (
	"context"
	"log"
	"time"

	"github.com/fiatjaf/eventstore"
	"github.com/fiatjaf/eventstore/sqlite3"
	nostr "github.com/nbd-wtf/go-nostr"
	"github.com/nbd-wtf/go-nostr/nip77"
)

// defaultBootstrapRelays são os relays consultados quando o kind:10002 do dono não é encontrado.
// Lista mínima e diversa geograficamente para garantir descoberta.
var defaultBootstrapRelays = []string{
	"wss://relay.libernet.app",
	"wss://relay.damus.io",
	"wss://nos.lol",
	"wss://relay.nostr.band",
}

// Sync puxe os eventos do ownerHex dos relays da rede para o banco local.
// Roda em goroutine separada (chamada com `go bootstrap.Sync(...)`).
// Erros individuais de relay são logados e ignorados — o relay já está servindo
// localmente mesmo sem o sync completar.
func Sync(ctx context.Context, db *sqlite3.SQLite3Backend, ownerHex string) {
	// Wraps sqlite3.SQLite3Backend como nostr.RelayStore para nip77.NegentropySync.
	store := eventstore.RelayWrapper{Store: db}

	// Descobrir relays outbox do dono via kind:10002.
	relays := discoverOutboxRelays(ctx, ownerHex)
	if len(relays) == 0 {
		relays = defaultBootstrapRelays
		log.Printf("bootstrap: kind:10002 não encontrado — usando relays padrão (%d)", len(relays))
	} else {
		log.Printf("bootstrap: %d relay(s) outbox encontrado(s) via kind:10002", len(relays))
	}

	filter := nostr.Filter{Authors: []string{ownerHex}}
	ok := 0
	for _, url := range relays {
		select {
		case <-ctx.Done():
			log.Printf("bootstrap: cancelado após %d/%d relays", ok, len(relays))
			return
		default:
		}
		log.Printf("bootstrap: sincronizando com %s ...", url)
		if err := nip77.NegentropySync(ctx, store, url, filter, nip77.Down); err != nil {
			log.Printf("bootstrap: %s erro: %v", url, err)
		} else {
			ok++
			log.Printf("bootstrap: %s OK", url)
		}
	}
	log.Printf("bootstrap: concluído (%d/%d relays com sucesso)", ok, len(relays))
}

// discoverOutboxRelays busca o kind:10002 do dono e extrai seus relays de escrita.
// Retorna nil se não encontrar (Sync vai usar defaultBootstrapRelays).
func discoverOutboxRelays(ctx context.Context, ownerHex string) []string {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	filter := nostr.Filter{
		Authors: []string{ownerHex},
		Kinds:   []int{10002},
		Limit:   1,
	}

	for _, relayURL := range defaultBootstrapRelays {
		select {
		case <-ctx.Done():
			return nil
		default:
		}

		r, err := nostr.RelayConnect(ctx, relayURL)
		if err != nil {
			continue
		}
		events, err := r.QuerySync(ctx, filter)
		r.Close()
		if err != nil || len(events) == 0 {
			continue
		}

		// Extrair tags r com write (ou sem direção especificada = bidirectional = inclui write).
		evt := events[0]
		var outbox []string
		seen := map[string]bool{}
		for _, tag := range evt.Tags {
			if len(tag) < 2 || tag[0] != "r" {
				continue
			}
			url := tag[1]
			if seen[url] {
				continue
			}
			// tag r com 3 campos: ["r", "url", "read"] → pular; sem 3º campo ou "write" → incluir.
			if len(tag) >= 3 && tag[2] == "read" {
				continue
			}
			outbox = append(outbox, url)
			seen[url] = true
		}
		if len(outbox) > 0 {
			// Garantir que os relays padrão também estejam na lista (para redundância).
			for _, def := range defaultBootstrapRelays {
				if !seen[def] {
					outbox = append(outbox, def)
					seen[def] = true
				}
			}
			return outbox
		}
	}
	return nil
}
