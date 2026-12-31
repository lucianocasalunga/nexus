//go:build darwin || windows || linux

// Nexus Relay — app de barra de menu para macOS/Windows/Linux.
// Gerencia o processo do relay e oferece controle via ícone no sistema.
package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
	"time"

	"github.com/getlantern/systray"
)

const version = "1.0.0"
const defaultPort = 4869 // porta do modo pessoal

var (
	relayCmd *exec.Cmd
	mu       sync.Mutex
)

func main() {
	systray.Run(onReady, onExit)
}

func onReady() {
	systray.SetTitle("")
	systray.SetTooltip("Nexus Relay v" + version)
	systray.SetTemplateIcon(iconData(), iconData())

	mStatus := systray.AddMenuItem("Iniciando relay…", "")
	mStatus.Disable()
	systray.AddSeparator()
	mOpen := systray.AddMenuItem("Abrir painel no browser", "")
	systray.AddSeparator()
	mStop := systray.AddMenuItem("Parar relay", "")
	mStart := systray.AddMenuItem("Iniciar relay", "")
	mStart.Hide()
	systray.AddSeparator()
	mQuit := systray.AddMenuItem("Sair", "")

	relayBin := relayBinaryPath()

	startRelay := func() {
		mu.Lock()
		defer mu.Unlock()
		if relayCmd != nil && relayCmd.Process != nil {
			return
		}
		// Sem a chave do dono o relay subiria no modo servidor (público).
		// O tray só roda o modo pessoal.
		if os.Getenv("NEXUS_OWNER_PUBKEY") == "" {
			mStatus.SetTitle("Defina NEXUS_OWNER_PUBKEY (chave pública hex)")
			mStop.Hide()
			mStart.Show()
			return
		}
		cmd := exec.Command(relayBin)
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if err := cmd.Start(); err != nil {
			mStatus.SetTitle("Erro ao iniciar relay")
			return
		}
		relayCmd = cmd
		mStatus.SetTitle("Rodando na porta " + strconv.Itoa(defaultPort))
		mStop.Show()
		mStart.Hide()
	}

	stopRelay := func() {
		mu.Lock()
		defer mu.Unlock()
		if relayCmd != nil && relayCmd.Process != nil {
			relayCmd.Process.Kill()
			relayCmd.Wait()
			relayCmd = nil
		}
		mStatus.SetTitle("Relay parado")
		mStop.Hide()
		mStart.Show()
	}

	go func() {
		// aguarda o binário do relay estar disponível
		for i := 0; i < 10; i++ {
			if _, err := os.Stat(relayBin); err == nil {
				break
			}
			time.Sleep(500 * time.Millisecond)
		}
		startRelay()
	}()

	for {
		select {
		case <-mOpen.ClickedCh:
			openBrowser("http://localhost:" + strconv.Itoa(defaultPort))
		case <-mStop.ClickedCh:
			stopRelay()
		case <-mStart.ClickedCh:
			startRelay()
		case <-mQuit.ClickedCh:
			stopRelay()
			systray.Quit()
			return
		}
	}
}

func onExit() {}

// relayBinaryPath retorna o path do binário do relay relativo ao executável atual.
// No app bundle macOS: Contents/MacOS/nexus-relay (ao lado do tray).
func relayBinaryPath() string {
	exe, err := os.Executable()
	if err != nil {
		return "nexus-relay"
	}
	dir := filepath.Dir(exe)
	name := "nexus-relay"
	if runtime.GOOS == "windows" {
		name = "nexus-relay.exe"
	}
	return filepath.Join(dir, name)
}

func openBrowser(url string) {
	switch runtime.GOOS {
	case "darwin":
		exec.Command("open", url).Start()
	case "windows":
		exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
	default:
		exec.Command("xdg-open", url).Start()
	}
}
