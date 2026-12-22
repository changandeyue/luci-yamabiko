"""Check a built manager on a linked, running router, without installing it or switching proxies."""
import argparse
import hashlib
import io
from pathlib import Path
import re
import subprocess
import tarfile

DIST = Path(__file__).resolve().parents[1] / 'dist'

# Keep all sensitive values on the device. Only fixed labels, result codes
# and elapsed times leave the router. Never run the package install scripts.
REMOTE = r'''
set -eu
umask 077
work=$(mktemp -d /tmp/tsubasa-check.XXXXXX)
trap 'cd /; rm -f "$work/manager"; rmdir "$work"' EXIT
cd "$work"
cat > manager
echo 'CHECKSUM  manager' | sha256sum -c - >/dev/null
chmod 700 manager
./manager list | jsonfilter -e '@.exitCheck' >/dev/null
source=$(uci -q get openclash.config.config_path)
case "$source" in /etc/openclash/config/*.yaml|/etc/openclash/config/*.yml) ;; *) exit 1;; esac
snapshot() {
    pidof mihomo || pidof clash
    pidof yamabiko
    ubus call service list '{"name":"tsubasa"}' | jsonfilter -e '@.tsubasa.instances.guard.pid'
    sha256sum /etc/config/tsubasa /etc/config/openclash /etc/tsubasa/link.json \
        /etc/openclash/custom/openclash_custom_overwrite.sh "$source" "/etc/openclash/${source##*/}" \
        /var/run/tsubasa/revision /usr/libexec/rpcd/tsubasa
    nft -s list table inet tsubasa_guard
    nft -s list chain inet fw4 openclash_output
    nft -s list chain inet fw4 openclash_mangle_output
}
get() { printf '%s' "$1" | jsonfilter -e "@.$2"; }
state() {
    status=$(echo '{}' | ./manager call status)
    for key in running socks linked; do [ "$(get "$status" "$key")" = true ] || exit 2; done
    [ "$(get "$status" pending)" = false ] || exit 2
    info=$(echo '{}' | ./manager call clashInfo)
    for key in ready active enabled; do [ "$(get "$info" "$key")" = true ] || exit 3; done
    sel=$(get "$info" selection)
    case "$sel" in other|selected|mismatch|unknown) echo "selection: $sel";; *) exit 4;; esac
}
before=$(snapshot)
state
first=$sel
rev=$(get "$status" revision)
instance=$(get "$status" instance)
[ -n "$rev" ] && [ -n "$instance" ] || exit 5
ok=1
case "$first" in other|selected) ;; *) ok=0;; esac
if [ 'PROBE' = 1 ] && [ "$ok" = 1 ]; then
    bad=$(printf '{"revision":"%s","instance":"stale"}' "$rev" | ./manager call exitCheck)
    [ "$(get "$bad" state)" = stale ] || exit 6
    out=$(printf '{"revision":"%s","instance":"%s"}' "$rev" "$instance" | ./manager call exitCheck)
    [ "$(get "$out" state)" = complete ] || exit 7
    for probe in cloudflare ipify; do
        code=$(get "$out" "$probe.code")
        ms=$(get "$out" "$probe.ms")
        case "$ms" in ''|*[!0-9]*) exit 8;; esac
        case "$code" in match) ;; different|public|certificate|timeout|invalid|failed|http) ok=0;; *) exit 9;; esac
        echo "$probe: $code ($ms ms)"
    done
fi
state
after=$(snapshot)
[ "$first" = "$sel" ] && [ "$instance" = "$(get "$status" instance)" ] && [ "$after" = "$before" ] || exit 10
echo 'processes, selection state, configuration and nft rules unchanged'
[ "$ok" = 1 ] || exit 11
'''


def extract(data, name):
    with tarfile.open(fileobj=io.BytesIO(data), mode='r:gz') as tar:
        member, = (m for m in tar if m.isfile() and m.name.removeprefix('./') == name)
        return tar.extractfile(member).read()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('router')
    parser.add_argument('--probe', action='store_true',
                        help='Also contact Cloudflare and ipify via the running SOCKS client; both see the exit IP.')
    args = parser.parse_args()
    manifest = (DIST / 'SHA256SUMS').read_text(encoding='ascii')
    matches = re.findall(r'^([a-f0-9]{64})  (luci-app-tsubasa_[0-9.-]+_x86_64\.ipk)$', manifest, re.M)
    if len(matches) != 1:
        raise SystemExit('Expected exactly one manager IPK in dist/SHA256SUMS')
    checksum, name = matches[0]
    data = (DIST / name).read_bytes()
    if hashlib.sha256(data).hexdigest() != checksum:
        raise SystemExit('Manager IPK checksum mismatch')
    binary = extract(extract(data, 'data.tar.gz'), 'usr/libexec/rpcd/tsubasa')
    script = REMOTE.replace('CHECKSUM', hashlib.sha256(binary).hexdigest()).replace('PROBE', str(int(args.probe)))
    result = subprocess.run(['ssh', '-T', '-o', 'BatchMode=yes', '-o', 'StrictHostKeyChecking=yes',
                             '-o', 'ClearAllForwardings=yes', '-o', 'ConnectTimeout=6', '--', args.router, script],
                            input=binary, timeout=75, stderr=subprocess.DEVNULL)
    if result.returncode:
        print(f'Check failed (exit {result.returncode}); no automatic changes or retries.')
    return result.returncode


if __name__ == '__main__':
    raise SystemExit(main())
