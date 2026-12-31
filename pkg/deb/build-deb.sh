#!/usr/bin/env bash
# Empacota o nexus-relay como .deb para Ubuntu/Debian amd64.
# Uso: build-deb.sh <binário> <versão> <outdir>
# Saída: <outdir>/nexus-linux-x64.deb
set -euo pipefail

BINARY="$1"
VERSION="${2:-1.0.0}"
OUTDIR="$3"

# Versão Debian não pode ter 'v' no início nem '-dirty' — sanitizar.
DEB_VERSION="${VERSION#v}"
DEB_VERSION="${DEB_VERSION%%-dirty}"

PKG=$(mktemp -d)
trap "rm -rf $PKG" EXIT

# Estrutura do pacote.
install -Dm755 "$BINARY"             "$PKG/usr/local/bin/nexus-relay"
install -Dm644 /dev/stdin            "$PKG/etc/nexus-relay.env" <<'ENV'
# Configuração do Nexus Relay Pessoal.
# Defina sua chave pública Nostr em formato hex (64 caracteres).
# Em qualquer app Nostr: configurações → "chave pública" → copiar hex.
#
# NEXUS_OWNER_PUBKEY=cole_sua_chave_hex_aqui
#
# Porta (padrão: 127.0.0.1:4869 no modo pessoal)
# NEXUS_GO_ADDR=127.0.0.1:4869
ENV

install -Dm644 /dev/stdin            "$PKG/usr/lib/systemd/user/nexus-relay.service" <<'SVC'
[Unit]
Description=Nexus Relay Pessoal — relay Nostr local
After=network-online.target
Wants=network-online.target

[Service]
EnvironmentFile=-/etc/nexus-relay.env
EnvironmentFile=-%h/.config/nexus-relay/env
ExecStart=/usr/local/bin/nexus-relay
Restart=on-failure
RestartSec=5

[Install]
WantedBy=default.target
SVC

install -Dm644 /dev/stdin            "$PKG/etc/xdg/autostart/nexus-relay.desktop" <<'DESK'
[Desktop Entry]
Type=Application
Name=Nexus Relay
Comment=Relay Nostr pessoal local
Exec=/usr/local/bin/nexus-relay
Terminal=true
Categories=Network;
X-GNOME-Autostart-enabled=false
DESK

# DEBIAN/control
mkdir -p "$PKG/DEBIAN"
cat > "$PKG/DEBIAN/control" <<CTL
Package: nexus-relay
Version: ${DEB_VERSION}
Architecture: amd64
Maintainer: LiberNet <contato@libernet.app>
Depends: libsqlite3-0
Description: Relay Nostr pessoal
 Roda um relay Nostr completo no seu computador.
 Armazena eventos localmente em SQLite e sincroniza
 com a rede via negentropy (NIP-77).
Homepage: https://libernet.app/nexus
CTL

# postinst: cria diretório de config do usuário e orienta
cat > "$PKG/DEBIAN/postinst" <<'POST'
#!/bin/sh
set -e
echo ""
echo "Nexus Relay instalado em /usr/local/bin/nexus-relay"
echo ""
echo "Para configurar:"
echo "  mkdir -p ~/.config/nexus-relay"
echo "  echo 'NEXUS_OWNER_PUBKEY=SUA_CHAVE_HEX' > ~/.config/nexus-relay/env"
echo ""
echo "Para iniciar agora:"
echo "  NEXUS_OWNER_PUBKEY=SUA_CHAVE_HEX nexus-relay"
echo ""
echo "Para iniciar automaticamente (systemd user):"
echo "  systemctl --user enable --now nexus-relay"
echo ""
POST
chmod 755 "$PKG/DEBIAN/postinst"

dpkg-deb --build --root-owner-group "$PKG" "${OUTDIR}/nexus-linux-x64.deb"
echo "  .deb gerado: ${OUTDIR}/nexus-linux-x64.deb"
