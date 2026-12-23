#!/bin/sh
# Replaces a stopped HiveOps with a newer build. It checks the SHA-256 value, backs
# up a SQLite database, keeps the old program, and puts it back if the new one
# cannot read the configuration. It never starts or stops HiveOps.
#
#   scripts/update-hiveops.sh SOURCE BACKUP_FOLDER BINARY [CONFIG_FILE]
#
# SOURCE is a folder, or the https address of one release, that holds the program
# and a SHA256SUMS file from the same publisher. ASSET names another program file.
# Set DATABASE_BACKED_UP=1 after backing up PostgreSQL, MySQL or MariaDB yourself.
set -eu
[ $# -ge 3 ] || { echo "usage: $0 SOURCE BACKUP_FOLDER BINARY [CONFIG_FILE]" >&2; exit 2; }
source=${1%/} backups=$2 binary=$(readlink -f "$3") config=${4:-}
asset=${ASSET:-hiveops-linux-amd64}
case $asset in *[!A-Za-z0-9._-]*) echo "The asset name is not valid." >&2; exit 2;; esac
[ -f "$binary" ] && [ -d "$backups" ] || { echo "The program or the backup folder does not exist." >&2; exit 2; }
for exe in /proc/[0-9]*/exe; do
	[ "$(readlink "$exe" 2>/dev/null || true)" != "$binary" ] || { echo "HiveOps is running. Stop it normally first." >&2; exit 1; }
done
run() { if [ -n "$config" ]; then "$binary" --config "$config" "$@"; else "$binary" "$@"; fi; }
stamp=$(date +%Y%m%d-%H%M%S)
new=$binary.new-$stamp old=$backups/hiveops-$stamp sums=$(mktemp)
swapped=
finish() {
	status=$?
	if [ -n "$swapped" ]; then cp -p "$old" "$new" && mv -f "$new" "$binary" && echo "The old program was put back." >&2; fi
	rm -f "$new" "$sums"
	exit $status
}
trap finish EXIT
trap 'exit 1' INT TERM
fetch() {
	case $source in
	https://*) curl --fail --silent --show-error --location --proto '=https' --proto-redir '=https' --max-time 600 --output "$2" "$source/$1" ;;
	*://*) echo "Use a folder or an https address." >&2; return 1 ;;
	*) cp "$source/$1" "$2" ;;
	esac
}
fetch SHA256SUMS "$sums"
fetch "$asset" "$new"
expected=$(awk -v name="$asset" 'length($1)==64 && ($2==name || $2=="*" name) {print tolower($1)}' "$sums")
actual=$(sha256sum "$new" | cut -d' ' -f1)
[ -n "$expected" ] && [ "$expected" = "$actual" ] || { echo "The checksum is missing or does not match. Nothing was changed." >&2; exit 1; }
if [ "${DATABASE_BACKED_UP:-}" != 1 ]; then
	run --backup-sqlite "$(readlink -f "$backups")/database-$stamp" || { echo "The database backup failed, so nothing was changed. HiveOps can only back up SQLite itself: back up another database with its own tools, then set DATABASE_BACKED_UP=1." >&2; exit 1; }
fi
cp -p "$binary" "$old"
chmod --reference="$binary" "$new" 2>/dev/null || chmod 755 "$new"
mv -f "$new" "$binary"
swapped=1
run --check-config || { echo "The new version does not accept this configuration." >&2; exit 1; }
swapped=
echo "Updated. Start HiveOps as usual. The old program is $old. To go back, restore the database backup from the same moment together with that program."
