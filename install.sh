#!/bin/bash
# Installs HiveOps on a Linux computer with systemd, or updates it. Run it from a
# checkout of the repository:
#
#   sudo bash install.sh                    install, or update an installation
#   sudo bash install.sh --port 8090        use another port for a new installation
#   sudo bash install.sh --restore FOLDER   install with the data of another HiveOps:
#                                           a --backup-sqlite folder that also holds
#                                           its credentials.key
#
# The program goes to /usr/local/bin/hiveops, everything else to /opt/hiveops. A new
# installation is in shadow mode, so it only watches your game servers.
set -euo pipefail
source=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
program=/usr/local/bin/hiveops home=/opt/hiveops unit=/etc/systemd/system/hiveops.service cache=/var/cache/hiveops-build
stop() { echo "STOPPED: $*" >&2; exit 1; }
port=8080 restore= backed_up=
while [ $# -gt 0 ]; do
	case $1 in
	--port) port=${2:-}; shift ;;
	--restore) restore=$(cd "${2:-}" 2>/dev/null && pwd) || stop "the folder after --restore does not exist"; shift ;;
	--database-backed-up) backed_up=1 ;;
	-h | --help) sed -n '2,13s/^# \{0,1\}//p' "${BASH_SOURCE[0]}"; exit 0 ;;
	*) stop "unknown option $1. See: bash install.sh --help" ;;
	esac
	shift || stop "a value is missing. See: bash install.sh --help"
done
[[ $port =~ ^[0-9]{1,5}$ ]] && [ "$port" -ge 1024 ] && [ "$port" -le 65535 ] || stop "the port must be 1024 to 65535"
[ "$(id -u)" = 0 ] || stop "run this with sudo: sudo bash install.sh"
[ -d /run/systemd/system ] || stop "this needs a Linux computer with systemd. On others, use Docker or build it as the README describes"
[ -f "$source/go.mod" ] && [ -d "$source/cmd/hiveops" ] || stop "run this from a checkout of the HiveOps repository"
case $(uname -m) in x86_64) arch=amd64 ;; aarch64 | arm64) arch=arm64 ;; *) stop "HiveOps has no build for $(uname -m)" ;; esac

installed=
if [ -f "$home/hiveops.json" ] && [ -x "$program" ] && [ -f "$unit" ]; then installed=1; fi
if [ -n "$installed" ]; then
	[ -z "$restore" ] || stop "HiveOps is installed already, so its data is not replaced"
else
	for f in "$home" "$program" "$unit"; do [ ! -e "$f" ] || stop "$f exists already, but not from a complete installation"; done
	if (exec 3<> "/dev/tcp/127.0.0.1/$port") 2>/dev/null; then stop "port $port is in use. Choose another one: sudo bash install.sh --port 8090"; fi
	if [ -n "$restore" ]; then
		for f in hiveops.db manifest.json credentials.key; do [ -f "$restore/$f" ] || stop "$restore has no $f"; done
	fi
fi

download() {
	if command -v curl >/dev/null; then curl -fsSL --proto '=https' --max-time 900 -o "$2" "$1"
	elif command -v wget >/dev/null; then wget -q -O "$2" "$1"
	else stop "install curl first"; fi
}
version=$(awk '$1 == "go" {print $2}' "$source/go.mod")
install -d -m 0755 "$cache"
go=$cache/go-$version/bin/go
if [ ! -x "$go" ]; then
	echo "Downloading Go $version, which builds HiveOps. It stays in $cache."
	file=go$version.linux-$arch.tar.gz
	download "https://dl.google.com/go/$file" "$cache/$file" || stop "Go could not be downloaded"
	download "https://dl.google.com/go/$file.sha256" "$cache/$file.sha256" || stop "the checksum of Go could not be downloaded"
	echo "$(head -c 64 "$cache/$file.sha256")  $cache/$file" | sha256sum --check --status || stop "the download of Go is damaged"
	rm -rf "$cache"/go-* "$cache/unpack"
	mkdir "$cache/unpack"
	tar -xzf "$cache/$file" -C "$cache/unpack"
	mv "$cache/unpack/go" "$cache/go-$version"
	rm -rf "$cache/unpack" "$cache/$file" "$cache/$file.sha256"
fi
echo "Building HiveOps. The first time takes a few minutes."
# When Go's download site refuses a file, it comes from the project itself. go.sum
# checks it either way.
(cd "$source" && env GOPROXY="${GOPROXY:-https://proxy.golang.org|direct}" HOME="$cache" GOPATH="$cache/path" GOCACHE="$cache/build" GOTOOLCHAIN=local GOFLAGS=-buildvcs=false CGO_ENABLED=0 GOOS=linux GOARCH="$arch" \
	"$go" build -trimpath -ldflags="-s -w" -o "$cache/hiveops" ./cmd/hiveops) || stop "HiveOps could not be built"

as_hiveops() { (cd "$home" && runuser -u hiveops -- "$@"); }
healthy() {
	for _ in $(seq "$1"); do
		if as_hiveops "$program" --healthcheck >/dev/null 2>&1; then return 0; fi
		sleep 1
	done
	journalctl -u hiveops -n 30 --no-pager >&2
	return 1
}

if [ -n "$installed" ]; then
	if cmp -s "$cache/hiveops" "$program"; then echo "This version is installed already."; exit 0; fi
	provider=$(sed -n 's/.*"database_provider"[: ]*"\([a-z]*\)".*/\1/p' "$home/hiveops.json")
	backups=$home/backups stamp=$(date +%Y%m%d-%H%M%S)
	install -d -m 0700 -o hiveops -g hiveops "$backups"
	if [ "${provider:-sqlite}" != sqlite ] && [ -z "$backed_up" ]; then stop "back up your $provider database with its own tools, then add --database-backed-up"; fi
	echo "Updating."
	systemctl stop hiveops
	if [ "${provider:-sqlite}" = sqlite ] && ! as_hiveops "$program" --backup-sqlite "$backups/database-$stamp"; then
		systemctl start hiveops
		stop "the backup failed, so nothing was changed"
	fi
	cp -p "$program" "$backups/hiveops-$stamp"
	install -m 0755 "$cache/hiveops" "$program.new"
	mv -f "$program.new" "$program"
	if ! as_hiveops "$program" --check-config; then
		cp -p "$backups/hiveops-$stamp" "$program.new" && mv -f "$program.new" "$program"
		systemctl start hiveops
		stop "the new version does not accept $home/hiveops.json, so the old one runs again"
	fi
	systemctl start hiveops
	healthy 300 || stop "the new version did not start. The old program and database are in $backups, both from $stamp"
	echo; echo "Updated. The old program and a backup of the database are in $backups. Delete old ones there when you no longer need them."
	exit 0
fi

done=
undo() { [ -n "$done" ] || { systemctl disable --now hiveops >/dev/null 2>&1 || true; rm -rf "$home" "$program" "$unit"; systemctl daemon-reload; echo "Nothing was installed. What had been copied was removed again." >&2; }; }
trap undo EXIT
trap 'exit 1' INT TERM
id hiveops >/dev/null 2>&1 || useradd --system --user-group --no-create-home --home-dir "$home" --shell /usr/sbin/nologin hiveops
install -m 0755 "$cache/hiveops" "$program"
install -d -m 0750 -o hiveops -g hiveops "$home" "$home/private"
sed "s/127\.0\.0\.1:8080/127.0.0.1:$port/; s|^  \"shadow\"|  \"credential_key_file\": \"./private/credentials.key\",\n  \"log_sources_file\": \"./log-sources.json\",\n&|" "$source/hiveops.example.json" > "$home/hiveops.json"
printf '{\n  "sources": [\n  ]\n}\n' > "$home/log-sources.json"
if [ -n "$restore" ]; then
	install -m 0600 "$restore/credentials.key" "$home/private/credentials.key"
	"$program" --restore-sqlite "$restore" --restore-dir "$home/data"
fi
chown -R hiveops:hiveops "$home"
chmod 0640 "$home/hiveops.json" "$home/log-sources.json"
[ -n "$restore" ] || as_hiveops "$program" --generate-credential-key ./private/credentials.key
as_hiveops "$program" --check-config
if [ -z "$restore" ]; then
	echo; echo "Your owner account for the website."
	made=
	for _ in 1 2 3; do
		printf 'Username [admin]: '
		read -r name || stop "no username was given"
		if as_hiveops "$program" --setup-admin --username "${name:-admin}"; then made=1; break; fi
	done
	[ -n "$made" ] || stop "the account could not be created"
fi
cat > "$unit" <<EOF
[Unit]
Description=HiveOps
After=network-online.target
Wants=network-online.target

[Service]
User=hiveops
WorkingDirectory=$home
ExecStart=$program
Restart=on-failure
RestartSec=5
TimeoutStopSec=60
# The game servers go first, and HiveOps can write nowhere but in its own folder.
Nice=10
NoNewPrivileges=true
ProtectSystem=strict
ProtectHome=read-only
PrivateTmp=true
ReadWritePaths=$home

[Install]
WantedBy=multi-user.target
EOF
systemctl daemon-reload
systemctl enable --quiet hiveops
systemctl start hiveops
healthy 60 || stop "HiveOps did not start"
done=1
cat <<EOF

HiveOps is installed and runs in shadow mode: it only watches your game servers.

  Open it here:              http://127.0.0.1:$port
  From another computer:     ssh -L $port:127.0.0.1:$port you@this-computer
                             and then open http://127.0.0.1:$port there
  Settings and data:         $home
  Follow game logs:          add your servers on the website, then their logs to
                             $home/log-sources.json. The account hiveops
                             must be able to read them.
  After changing a file:     sudo systemctl restart hiveops
  Update:                    git pull, then sudo bash install.sh
EOF
