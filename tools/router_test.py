"""Run the built IPKs on an OpenWrt x86_64 router, only inside a disposable sandbox."""
import argparse
import hashlib
import io
import os
from pathlib import Path
import subprocess
import tarfile
import tempfile

ROOT = Path(__file__).resolve().parents[1]
REMOTE = r'''
set -eu
umask 077
work=$(mktemp -d /tmp/tsubasa-test.XXXXXX)
trap 'rm -rf "$work"' EXIT
cd "$work"
mkdir -p box/tmp box/proc box/dev box/etc/config box/etc/init.d box/etc/rc.d box/etc/opkg box/usr/lib/opkg/info box/usr/bin box/usr/libexec box/usr/share box/lib
mkdir -p box/dev/net
for dev in null zero urandom net/tun; do touch box/dev/$dev; done
tar xzf -
(cd box/tmp && sha256sum -c SHA256SUMS)
ln -s tmp box/var
cp -a /bin /sbin box/
cp -a /lib/*.so* /lib/functions* /lib/config box/lib/
cp -a /usr/lib/*.so* box/usr/lib/
# Strip only the two target packages from the disposable copy, so a
# router with an installed manager can still exercise a clean installation.
awk 'BEGIN { RS=""; ORS="\n\n" } !/^Package: (luci-app-tsubasa|yamabiko)\n/' /usr/lib/opkg/status >box/usr/lib/opkg/status
cp -a /usr/lib/opkg/info/*.list box/usr/lib/opkg/info/
rm -f box/usr/lib/opkg/info/yamabiko.list box/usr/lib/opkg/info/luci-app-tsubasa.list
mkdir -p box/etc/hotplug.d
cp -a /usr/libexec/ip-full /usr/libexec/tar-gnu box/usr/libexec/
cp -a /usr/share/libubox box/usr/share/
for f in /usr/bin/*; do
    if [ -L "$f" ] && [ "$(readlink -f "$f")" = /bin/busybox ]; then cp -a "$f" box/usr/bin/; fi
done
cp -a /usr/bin/jshn /usr/bin/jsonfilter box/usr/bin/
# Only reuse executables. No live service socket, UCI or subscription enters the test.
if [ -x /usr/bin/ruby ] && [ -x /etc/openclash/clash ]; then
    cp -a /usr/lib/ruby box/usr/lib/
    cp -L /usr/bin/ruby box/usr/bin/ruby
    cp -L /etc/openclash/clash box/tmp/mihomo
fi
cp /etc/rc.common /etc/opkg.conf box/etc/
cp /etc/init.d/rpcd box/etc/init.d/
printf 'root:x:0:0:root:/root:/bin/sh\n' > box/etc/passwd
printf 'root:x:0:\n' > box/etc/group
touch box/etc/shadow
chmod 755 sandbox box box/tmp box/usr box/usr/bin box/usr/lib box/etc box/lib
./sandbox
'''


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('router')
    args = parser.parse_args()
    dist = ROOT / 'dist'
    files = [dist / line.split()[1] for line in (dist / 'SHA256SUMS').read_text().splitlines()]
    if len(files) != 4 or any(f.parent != dist or f.suffix != '.ipk' for f in files):
        raise SystemExit('Build the app and the core packages first')
    with tempfile.TemporaryDirectory() as tmp:
        exe = Path(tmp) / 'sandbox'
        subprocess.run(['go', 'build', '-trimpath', '-ldflags=-s -w', '-o', str(exe), 'tools/sandbox_linux.go'],
                       cwd=ROOT, env=dict(os.environ, GOOS='linux', GOARCH='amd64', CGO_ENABLED='0'), check=True)
        buf = io.BytesIO()
        with tarfile.open(fileobj=buf, mode='w:gz', format=tarfile.GNU_FORMAT) as tar:
            tar.add(exe, 'sandbox')
            name = 'tsubasa-1.0.0-rc.2.5-linux-amd64'
            peer = ROOT / '.cache' / (name + '.tar.gz')
            if peer.exists():
                data = peer.read_bytes()
                if hashlib.sha256(data).hexdigest() != '749f056087f2147c1b1fb47c4bf1df308fca36837a65a9f04e0d1a03262d4d76':
                    raise SystemExit('Unexpected test peer SHA256')
                with tarfile.open(fileobj=io.BytesIO(data)) as upstream:
                    binary = upstream.extractfile(name + '/tsubasa-tun').read()
                item = tarfile.TarInfo('box/tmp/peer')
                item.mode, item.size = 0o755, len(binary)
                tar.addfile(item, io.BytesIO(binary))
                subprocess.run(['go', 'build', '-trimpath', '-ldflags=-s -w', '-o', str(exe), 'tests/routerprobe.go'],
                               cwd=ROOT, env=dict(os.environ, GOOS='linux', GOARCH='amd64', CGO_ENABLED='0'), check=True)
                tar.add(exe, 'box/tmp/probe')
            old = ROOT / '.cache/previous/luci-app-tsubasa_0.1.0-1_x86_64.ipk'
            if old.is_file() and hashlib.sha256(old.read_bytes()).hexdigest() == '20b3f77af391c2f74113db6403c944f1bcc05f3944a8f4ad26a4cba0e7279184':
                tar.add(old, 'box/tmp/previous.ipk')
            for f in [*files, dist / 'SHA256SUMS']:
                tar.add(f, 'box/tmp/' + f.name)
            script = (ROOT / 'tests/router.sh').read_text(encoding='utf8').encode()
            item = tarfile.TarInfo('box/tmp/test.sh')
            item.size = len(script)
            tar.addfile(item, io.BytesIO(script))
        result = subprocess.run(['ssh', '-T', '-o', 'BatchMode=yes', '-o', 'StrictHostKeyChecking=yes',
                                 '-o', 'ClearAllForwardings=yes', '-o', 'ConnectTimeout=6', '--', args.router, REMOTE],
                                input=buf.getvalue(), timeout=160)
        raise SystemExit(result.returncode)


if __name__ == '__main__':
    main()
