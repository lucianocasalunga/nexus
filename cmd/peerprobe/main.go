// Veto #3: manda frames PEER_* (NIP-NX) crus e confirma que o khatru NÃO
// derruba a conexão nem o relay — deve responder NOTICE e seguir servindo.
// Testa: (1) PEER_REQUEST bem-formado, (2) lixo não-JSON, (3) REQ normal depois
// (prova que a conexão sobreviveu a tudo).
package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/coder/websocket"
)

func main() {
	url := os.Getenv("PROBE_URL")
	if url == "" {
		url = "ws://127.0.0.1:7778"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	c, _, err := websocket.Dial(ctx, url, nil)
	if err != nil {
		fail("Dial", err)
	}
	defer c.Close(websocket.StatusNormalClosure, "")

	frames := []struct{ name, payload string }{
		{"PEER_REQUEST bem-formado", `["PEER_REQUEST",{"peer":"abc","sdp":"x"}]`},
		{"PEER_SIGNAL_RELAY", `["PEER_SIGNAL_RELAY",{"to":"npub1","data":"y"}]`},
		{"lixo nao-JSON", `PEER isto nao eh json valido`},
		{"array vazio", `[]`},
	}

	survived := true
	for _, f := range frames {
		if err := c.Write(ctx, websocket.MessageText, []byte(f.payload)); err != nil {
			fmt.Printf("  [%s] FALHA no Write (conexão morreu): %v\n", f.name, err)
			survived = false
			break
		}
		// tenta ler resposta (NOTICE esperado); timeout curto = sem resposta é OK também
		rctx, rcancel := context.WithTimeout(ctx, 3*time.Second)
		_, data, rerr := c.Read(rctx)
		rcancel()
		if rerr != nil {
			fmt.Printf("  [%s] enviado; sem resposta em 3s (ok, conexão segue)\n", f.name)
		} else {
			fmt.Printf("  [%s] resposta: %s\n", f.name, truncate(string(data), 120))
		}
	}

	if !survived {
		fmt.Println("VETO #3 FALHOU ❌ — conexão caiu ao receber PEER_*")
		os.Exit(1)
	}

	// prova final: REQ normal na MESMA conexão
	fmt.Println("  --- REQ normal na mesma conexão (prova de sobrevivência) ---")
	if err := c.Write(ctx, websocket.MessageText, []byte(`["REQ","probe",{"kinds":[1],"limit":1}]`)); err != nil {
		fail("Write REQ", err)
	}
	got := ""
	for i := 0; i < 5; i++ {
		rctx, rcancel := context.WithTimeout(ctx, 5*time.Second)
		_, data, rerr := c.Read(rctx)
		rcancel()
		if rerr != nil {
			break
		}
		got = truncate(string(data), 100)
		fmt.Printf("  REQ resposta: %s\n", got)
		if len(data) > 6 && string(data[2:6]) == "EOSE" {
			break
		}
		if len(data) > 7 && string(data[2:7]) == "EVENT" {
			// pega o EOSE em seguida
			continue
		}
	}
	if got == "" {
		fmt.Println("VETO #3 PARCIAL ⚠️ — conexão sobreviveu aos PEER_* mas REQ não respondeu")
		os.Exit(2)
	}
	fmt.Println("VETO #3 OK ✅ — PEER_* tratado sem violência, REQ normal segue funcionando")
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}
func fail(step string, err error) {
	fmt.Printf("FALHA em %s: %v\n", step, err)
	os.Exit(1)
}
