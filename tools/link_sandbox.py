"""Test the installed adapter and Smart core with synthetic data in a disposable OpenWrt x86_64 sandbox."""
import argparse
import hashlib
import io
import os
from pathlib import Path
import subprocess
import tarfile
import tempfile

ROOT = Path(__file__).resolve().parents[1]

# The launcher creates PID, mount and network namespaces, then chroots. Never
# fall back to the host, including if a firmware lacks namespace support.
TEST = r'''
[ "$$" = 1 ] && [ "$PWD" = /tmp ] && [ ! -e /sys ] || exit 1
[ ! -e /etc/config/openclash ] && [ ! -e /var/run/ubus/ubus.sock ] || exit 1
current=$(/bin/busybox readlink /proc/self/ns/net)
parent=$(/bin/busybox cat /tmp/parent-ns)
[ -n "$current" ] && [ -n "$parent" ] && [ "$current" != "$parent" ] || exit 1
ip -o link show lo >/dev/null
active=$(ip -o link show up)
routes=$(ip route show)
[ -z "$active" ] && [ -z "$routes" ] || exit 1
links=$(ip -o link show)
printf '%s\n' "$links" | while read -r number name rest; do
    case "$name" in
        lo:|ip6tnl0@NONE:|tunl0@NONE:|sit0@NONE:|gre0@NONE:|gretap0@NONE:|erspan0@NONE:|ip6gre0@NONE:) ;;
        *) exit 1;;
    esac
done
ip link set lo up
export RUBY_TEST_BIN=/usr/bin/ruby MIHOMO_TEST_BIN=/tmp/mihomo
/tmp/mihomo -v | /bin/busybox head -1
/tmp/backend.test -test.run '^TestOfflineGroupMembership$' -test.timeout 45s -test.v
TSUBASA_TEST_NFT=1 /tmp/backend.test -test.run '^TestNftNamespace$' -test.timeout 16s -test.v
'''

REMOTE = r'''
set -eu
umask 077
work=$(mktemp -d /tmp/tsubasa-nstest.XXXXXX)
trap 'cd /; rm -rf "$work"' EXIT
cd "$work"
cat > tests.tar.gz
echo 'CHECKSUM  tests.tar.gz' | sha256sum -c -
tar xzf tests.tar.gz
mkdir -p box/dev box/proc box/lib box/bin box/etc box/usr/bin box/usr/sbin box/usr/lib box/sbin box/root/usr/share/tsubasa
touch box/dev/null box/dev/zero box/dev/urandom
cp -L /bin/busybox box/bin/busybox
ln -s busybox box/bin/sh
readlink /proc/self/ns/net > box/tmp/parent-ns
cp -a /lib/*.so* box/lib/
cp -a /usr/lib/*.so* box/usr/lib/
cp -a /usr/lib/ruby box/usr/lib/
cp -L /usr/bin/ruby box/usr/bin/ruby
cp -L /usr/sbin/nft box/usr/sbin/nft
cp -L /sbin/ip box/sbin/ip
cp -L /etc/openclash/clash box/tmp/mihomo
cp -L /usr/share/tsubasa/adapter.rb box/root/usr/share/tsubasa/adapter.rb
printf 'root:x:0:0:root:/root:/bin/sh\n' > box/etc/passwd
printf 'root:x:0:\n' > box/etc/group
chmod 755 sandbox box box/tmp box/tmp/backend.test box/tmp/mihomo box/dev box/proc
./sandbox
'''


def build_tests():
    env = dict(os.environ, CGO_ENABLED='0', GOOS='linux', GOARCH='amd64', GOAMD64='v1')
    files = [('sandbox', ['build'], 'tools/sandbox_linux.go'),
             ('box/tmp/backend.test', ['test', '-c'], './backend')]
    buf = io.BytesIO()
    with tempfile.TemporaryDirectory() as tmp, tarfile.open(fileobj=buf, mode='w:gz', format=tarfile.GNU_FORMAT) as tar:
        for dest, command, source in files:
            out = Path(tmp) / Path(dest).name
            subprocess.run(['go', *command, '-trimpath', '-ldflags=-s -w', '-o', str(out), source],
                           cwd=ROOT, env=env, check=True)
            tar.add(out, dest)
        script = TEST.encode('ascii')
        item = tarfile.TarInfo('box/tmp/test.sh')
        item.size = len(script)
        tar.addfile(item, io.BytesIO(script))
    return buf.getvalue()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('router')
    args = parser.parse_args()
    payload = build_tests()
    remote = REMOTE.replace('CHECKSUM', hashlib.sha256(payload).hexdigest())
    return subprocess.run(['ssh', '-T', '-o', 'BatchMode=yes', '-o', 'StrictHostKeyChecking=yes',
                           '-o', 'ClearAllForwardings=yes', '-o', 'ConnectTimeout=6', '--', args.router,
                           remote], input=payload, timeout=100).returncode


if __name__ == '__main__':
    raise SystemExit(main())
