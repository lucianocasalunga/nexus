// Pacote announce implementa o auto-anúncio de nós Nexus via kind:30166 (NIP-66 style).
// Cada nó publica um evento substituível com seu endpoint e região, permitindo que
// clientes descubram nós dinamicamente em vez de depender de uma lista hardcoded.
//
// Formato do evento kind:30166:
//
//	tags:
//	  ["d",       "<wss://endpoint>"]  — identificador único do nó
//	  ["n",       "nexus"]             — marca como nó da rede Nexus
//	  ["url",     "<wss://endpoint>"]  — URL pública do relay
//	  ["geo",     "<ISO-3166>"]        — região (ex: "BR", "IL", "DE")
//	  ["version", "<semver>"]          — versão do software
//	  ["expiration", "<unix+7200>"]    — TTL de 2h; nó offline some automaticamente
package announce

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	nostr "github.com/nbd-wtf/go-nostr"
)

const (
	announceKind     = 30166
	announceTTL      = 2 * time.Hour
	announceInterval = 1 * time.Hour
	upstreamRelay    = "wss://relay.libernet.app"
)

// Start publica o anúncio do nó imediatamente e renova a cada hora.
// Bloqueante — deve ser chamado em goroutine.
// dataDir: diretório onde a chave do nó é persistida.
// endpoint: URL pública do relay (ex: "wss://nexus.libernet.app").
// geo: código ISO 3166-1 alpha-2 (ex: "IL", "BR"). Vazio = omite a tag.
// version: versão do software (ex: "2.0.0").
func Start(ctx context.Context, dataDir, endpoint, geo, version string) {
	sk, err := loadOrGenKey(dataDir)
	if err != nil {
		log.Printf("[announce] erro ao carregar chave: %v", err)
		return
	}
	pk, _ := nostr.GetPublicKey(sk)
	log.Printf("[announce] identidade do nó: %s…", pk[:16])

	publish := func() {
		if err := publishAnnounce(ctx, sk, endpoint, geo, version); err != nil {
			log.Printf("[announce] falha ao publicar: %v", err)
		} else {
			log.Printf("[announce] kind:30166 publicado — endpoint=%s geo=%s", endpoint, geo)
		}
	}

	publish()
	t := time.NewTicker(announceInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			publish()
		}
	}
}

func publishAnnounce(ctx context.Context, sk, endpoint, geo, version string) error {
	expiry := strconv.FormatInt(time.Now().Add(announceTTL).Unix(), 10)
	tags := nostr.Tags{
		{"d", endpoint},
		{"n", "nexus"},
		{"url", endpoint},
		{"version", version},
		{"expiration", expiry},
		{"N", "77"}, // negentropy
	}
	if geo != "" {
		tags = append(tags, nostr.Tag{"geo", geo})
	}

	evt := nostr.Event{
		Kind:      announceKind,
		CreatedAt: nostr.Timestamp(time.Now().Unix()),
		Tags:      tags,
		Content:   "",
	}
	if err := evt.Sign(sk); err != nil {
		return fmt.Errorf("Sign: %w", err)
	}

	pubCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	r, err := nostr.RelayConnect(pubCtx, upstreamRelay)
	if err != nil {
		return fmt.Errorf("connect %s: %w", upstreamRelay, err)
	}
	defer r.Close()

	if err := r.Publish(pubCtx, evt); err != nil {
		return fmt.Errorf("publish: %w", err)
	}
	return nil
}

// loadOrGenKey carrega a chave privada do arquivo <dataDir>/.node-key,
// gerando e persistindo uma nova se ainda não existir.
func loadOrGenKey(dataDir string) (string, error) {
	keyPath := filepath.Join(dataDir, ".node-key")
	data, err := os.ReadFile(keyPath)
	if err == nil {
		sk := strings.TrimSpace(string(data))
		if len(sk) == 64 {
			return sk, nil
		}
	}
	// Gera nova chave
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("gerar chave: %w", err)
	}
	sk := hex.EncodeToString(raw)
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return "", err
	}
	if err := os.WriteFile(keyPath, []byte(sk), 0o600); err != nil {
		return "", fmt.Errorf("salvar chave: %w", err)
	}
	log.Printf("[announce] nova chave de nó gerada em %s", keyPath)
	return sk, nil
}
