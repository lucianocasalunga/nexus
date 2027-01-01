package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	_ "net/http/pprof"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"github.com/fiatjaf/eventstore/sqlite3"
	"github.com/fiatjaf/khatru"
	"github.com/nbd-wtf/go-nostr"
	"github.com/nbd-wtf/go-nostr/nip11"

	"nexus-go/internal/announce"
	"nexus-go/internal/bootstrap"
)

// version é injetado via ldflags no build: -X main.version=$(git describe --always --dirty)
// Exposto no NIP-11 — permite verificar exatamente qual commit está em produção.
var version = "dev"

// defaultDataDir retorna o diretório de dados padrão por SO.
// Usado no modo relay pessoal quando NEXUS_GO_DATA não está definido.
func defaultDataDir() string {
	switch runtime.GOOS {
	case "windows":
		if appdata := os.Getenv("APPDATA"); appdata != "" {
			return filepath.Join(appdata, "Nexus", "data")
		}
	case "darwin":
		home, _ := os.UserHomeDir()
		return filepath.Join(home, "Library", "Application Support", "Nexus", "data")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".nexus", "data")
}

// envOr devolve a variável de ambiente k, ou def se ela estiver vazia.
func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func main() {
	// Contexto raiz cancelado por SIGTERM/SIGINT — um único handler para todos os subsistemas.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// --- Modo: relay pessoal vs servidor ---
	// NEXUS_OWNER_PUBKEY em hex (64 chars). Aceitar npub exigiria nip19 que não está no vendor.
	ownerPubkey := os.Getenv("NEXUS_OWNER_PUBKEY")
	if ownerPubkey != "" && !nostr.IsValidPublicKey(ownerPubkey) {
		fmt.Fprintf(os.Stderr, "NEXUS_OWNER_PUBKEY inválido — use a chave pública em formato hex (64 caracteres).\n")
		fmt.Fprintf(os.Stderr, "Dica: em qualquer app Nostr, copie sua 'chave pública hex', não o npub.\n")
		os.Exit(1)
	}
	personalMode := ownerPubkey != ""

	// --- Relay ---
	relay := khatru.NewRelay()
	relay.Negentropy = true
	relay.Info.Software = "nexus-go"
	relay.Info.Version = version
	// NIP-11: identidade do relay vem do ambiente (NEXUS_INFO_*), para cada operador
	// publicar a sua. Sem variável, fica o padrão genérico abaixo.
	if personalMode {
		relay.Info.Name = envOr("NEXUS_INFO_NAME", "Nexus Personal Relay")
		relay.Info.Description = envOr("NEXUS_INFO_DESCRIPTION", "Personal Nostr relay that syncs with the network automatically.")
		relay.Info.PubKey = envOr("NEXUS_INFO_PUBKEY", ownerPubkey)
	} else {
		relay.Info.Name = envOr("NEXUS_INFO_NAME", "Nexus")
		relay.Info.Description = envOr("NEXUS_INFO_DESCRIPTION", "Nostr relay with full-text search (NIP-50), auth (NIP-42) and negentropy sync (NIP-77).")
		relay.Info.PubKey = os.Getenv("NEXUS_INFO_PUBKEY")
	}
	if relay.Info.PubKey != "" && !nostr.IsValidPublicKey(relay.Info.PubKey) {
		fmt.Fprintf(os.Stderr, "NEXUS_INFO_PUBKEY inválido — use hex (64 caracteres).\n")
		os.Exit(1)
	}
	relay.Info.Contact = os.Getenv("NEXUS_INFO_CONTACT")
	relay.Info.PostingPolicy = os.Getenv("NEXUS_INFO_POSTING_POLICY")
	relay.Info.Icon = os.Getenv("NEXUS_INFO_ICON")
	relay.Info.Banner = os.Getenv("NEXUS_INFO_BANNER")
	relay.Info.Limitation = &nip11.RelayLimitationDocument{MaxLimit: 500}
	relay.Info.AddSupportedNIP(2)  // follow lists
	relay.Info.AddSupportedNIP(4)  // DM legado
	relay.Info.AddSupportedNIP(17) // DM gift-wrap
	relay.Info.AddSupportedNIP(22) // comentários
	relay.Info.AddSupportedNIP(28) // chat público
	relay.Info.AddSupportedNIP(33) // replaceable parametrizados
	relay.Info.AddSupportedNIP(50) // search

	// --- Storage: SQLite WAL ---
	dataDir := os.Getenv("NEXUS_GO_DATA")
	if dataDir == "" {
		if personalMode {
			dataDir = defaultDataDir()
		} else {
			dataDir = "./data"
		}
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		panic(err)
	}
	dbPath := filepath.Join(dataDir, "nexus.db")
	// WAL: leituras e escritas não se bloqueiam mutuamente.
	// synchronous=NORMAL: durável sem fsync por transação (WAL garante recovery).
	// busy_timeout=5000: espera até 5s em vez de retornar SQLITE_BUSY.
	// cache_size=-8000: page cache de ~8MB.
	db := &sqlite3.SQLite3Backend{
		DatabaseURL: "file:" + dbPath + "?_journal_mode=WAL&_synchronous=NORMAL&_busy_timeout=5000&_cache_size=-8000&_wal_autocheckpoint=200",
	}
	if err := db.Init(); err != nil {
		panic(err)
	}
	_ = os.Chmod(dbPath, 0o600) // banco só do dono (WAL/SHM herdam do arquivo principal)
	defer db.Close()
	// Cada conexão SQLite (mattn/go-sqlite3) cria 1 thread OS via cgo.
	// Sem limite: pool abre conexões ilimitadas sob carga → pthread_create failed.
	// WAL suporta N leitores + 1 escritor; 16 conexões são mais que suficientes.
	db.DB.SetMaxOpenConns(16)
	db.DB.SetMaxIdleConns(4)
	db.DB.SetConnMaxLifetime(5 * time.Minute)

	relay.StoreEvent = append(relay.StoreEvent, db.SaveEvent)
	relay.QueryEvents = append(relay.QueryEvents, db.QueryEvents)
	relay.CountEvents = append(relay.CountEvents, db.CountEvents)
	relay.DeleteEvent = append(relay.DeleteEvent, db.DeleteEvent)
	relay.ReplaceEvent = append(relay.ReplaceEvent, db.ReplaceEvent)

	// --- Políticas de escrita ---

	// Efêmeros bloqueados em ambos os modos.
	relay.RejectEvent = append(relay.RejectEvent,
		func(_ context.Context, evt *nostr.Event) (bool, string) {
			if evt.Kind >= 20000 && evt.Kind < 30000 {
				return true, "blocked: ephemeral events not accepted"
			}
			return false, ""
		},
	)

	if personalMode {
		// Modo relay pessoal: owner aceita tudo; outros só kinds essenciais.
		//   kind:0     — perfil de contatos (resolver nomes/avatares de quem envia DM)
		//   kind:10002 — relay list NIP-65 (gossip/routing funcionar)
		//   kind:1059  — DM gift-wrap NIP-17 (receber mensagens criptografadas)
		openKinds := map[int]bool{0: true, 10002: true, 1059: true}
		relay.RejectEvent = append(relay.RejectEvent,
			func(_ context.Context, evt *nostr.Event) (bool, string) {
				if evt.PubKey == ownerPubkey {
					return false, ""
				}
				if openKinds[evt.Kind] {
					return false, ""
				}
				return true, "blocked: relay pessoal — só o dono pode publicar"
			},
		)
		fmt.Printf("modo: relay pessoal (owner: %s…)\n", ownerPubkey[:16])
	} else {
		// Modo servidor: limites por IP (ver ratelimit.go).
		rateLimited := setupRateLimit(relay)

		// Hook HTTP opcional de política de escrita (blacklist/anti-spam), só se
		// NEXUS_GO_SIDECAR_URL estiver definido. Fail-closed: se o sidecar falhar ou
		// demorar, o evento é recusado (o cliente reenvia). NEXUS_GO_SIDECAR_FAIL_OPEN=1
		// volta ao comportamento antigo (aceitar quando o sidecar falha).
		sidecarURL := os.Getenv("NEXUS_GO_SIDECAR_URL")
		if sidecarURL != "" {
			failOpen := os.Getenv("NEXUS_GO_SIDECAR_FAIL_OPEN") == "1"
			sidecarClient := &http.Client{Timeout: 1500 * time.Millisecond}
			unavailable := func() (bool, string) {
				if failOpen {
					return false, ""
				}
				return true, "error: write policy unavailable, try again"
			}
			relay.RejectEvent = append(relay.RejectEvent, func(_ context.Context, evt *nostr.Event) (bool, string) {
				body, _ := json.Marshal(map[string]any{"event": evt})
				resp, err := sidecarClient.Post(sidecarURL, "application/json", bytes.NewReader(body))
				if err != nil {
					return unavailable()
				}
				defer resp.Body.Close()
				if resp.StatusCode != http.StatusOK {
					return unavailable()
				}
				var result struct {
					Action string `json:"action"`
					Msg    string `json:"msg"`
				}
				if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
					return unavailable()
				}
				switch result.Action {
				case "accept":
					return false, ""
				case "reject":
					return true, result.Msg
				default:
					return unavailable()
				}
			})
		}
		fmt.Printf("modo: servidor (sidecar: %q, rate limit: %v)\n", sidecarURL, rateLimited)
	}

	// --- pprof em localhost ---
	// Acessível via: go tool pprof http://127.0.0.1:6060/debug/pprof/profile
	go func() {
		if err := http.ListenAndServe("127.0.0.1:6060", nil); err != nil {
			fmt.Fprintf(os.Stderr, "pprof: %v\n", err)
		}
	}()

	// --- GEO P2P: auto-anúncio via kind:30166 ---
	// Ativado por NEXUS_NODE_ENDPOINT (ex: wss://nexus.libernet.app).
	// No modo pessoal é opt-in: se NEXUS_NODE_ENDPOINT não estiver definido, não anuncia
	// (e não expõe o IP do dono na rede sem consentimento explícito).
	nodeEndpoint := os.Getenv("NEXUS_NODE_ENDPOINT")
	nodeGeo := os.Getenv("NEXUS_NODE_GEO")
	if nodeEndpoint != "" {
		go announce.Start(ctx, dataDir, nodeEndpoint, nodeGeo, version)
	}

	// --- Bootstrap de sync (modo pessoal) ---
	// Busca eventos do owner nos relays conhecidos e os traz pro banco local.
	// Roda em background — o relay já aceita conexões enquanto o sync acontece.
	if personalMode {
		go bootstrap.Sync(ctx, db, ownerPubkey)
	}

	// --- Servidor ---
	addr := os.Getenv("NEXUS_GO_ADDR")
	if addr == "" {
		if personalMode {
			addr = "127.0.0.1:4869" // mesma porta do Citrine — apps Nostr já conhecem
		} else {
			// Só localhost por padrão: expor na rede exige NEXUS_GO_ADDR explícito
			// (ex.: 0.0.0.0:7779 atrás de um proxy TLS).
			addr = "127.0.0.1:7779"
		}
	}
	fmt.Printf("Nexus-Go %s rodando em ws://%s\n", version, addr)
	fmt.Printf("banco: %s\n", dbPath)

	srv := &http.Server{Addr: addr, Handler: relay}
	go func() {
		<-ctx.Done()
		_ = srv.Shutdown(context.Background())
	}()
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		panic(err)
	}
}
