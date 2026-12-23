"""Build OpenWrt 24.10 opkg archives for rockchip/armv8 (aarch64_generic)."""
import argparse
import gzip
import hashlib
import io
import os
from pathlib import Path, PurePosixPath
import subprocess
import tarfile
import tempfile

ROOT = Path(__file__).resolve().parent
DIST = ROOT / 'dist'
APP_VERSION = '0.5.1-1'
OPKG_ARCH = 'aarch64_generic'
GO_ARCH = 'arm64'

DEFAULT_CORE_RELEASES = {
    '1.0.0-rc.2.5': '',
    '310.29': '',
    '301.01': '',
}

env_core_version = os.environ.get('CORE_VERSION', '').strip().lstrip('v')
if env_core_version:
    CORE_RELEASES = {env_core_version: ''}
else:
    CORE_RELEASES = DEFAULT_CORE_RELEASES


def archive(entries):
    buf = io.BytesIO()
    with tarfile.open(fileobj=buf, mode='w', format=tarfile.GNU_FORMAT) as tar:
        dirs = {d for path in entries for d in PurePosixPath(path).parents if d.parts}
        for directory in sorted(dirs):
            member = tarfile.TarInfo('./' + str(directory) + '/')
            member.type, member.mode = tarfile.DIRTYPE, 0o755
            tar.addfile(member)
        for path, (data, mode) in entries.items():
            member = tarfile.TarInfo('./' + path)
            member.mode, member.size = mode, len(data)
            tar.addfile(member, io.BytesIO(data))
    data = gzip.compress(buf.getvalue(), compresslevel=9, mtime=0)
    return data[:9] + b'\xff' + data[10:]


def package(name, version, fields, files, scripts):
    payload = archive(files)
    control = (f'Package: {name}\nVersion: {version}\nArchitecture: {OPKG_ARCH}\n'
               f'Maintainer: Tsubasa\nInstalled-Size: {len(gzip.decompress(payload))}\n{fields}\n')
    metadata = {'control': (control.encode(), 0o644)}
    for key, filename in scripts.items():
        metadata[key] = ((ROOT / 'packaging' / filename).read_text(encoding='utf8').encode(), 0o755)
    ipk = archive({'debian-binary': (b'2.0\n', 0o644), 'data.tar.gz': (payload, 0o644),
                   'control.tar.gz': (archive(metadata), 0o644)})
    DIST.mkdir(exist_ok=True)
    path = DIST / f'{name}_{version}_{OPKG_ARCH}.ipk'
    path.write_bytes(ipk)
    print(hashlib.sha256(ipk).hexdigest(), path.name)


def core(version, upstream_hash, download):
    name = f'yamabiko-{version}-linux-{GO_ARCH}'
    source = ROOT / '.cache' / (name + '.tar.gz')
    if download and not source.exists():
        source.parent.mkdir(exist_ok=True)
        url = f'https://github.com/AFK-in-RL/yamabiko/releases/download/v{version}/{source.name}'
        subprocess.run(['curl', '-fsSL', '--max-time', '120', '-o', str(source), url], check=True)
    if not source.exists():
        raise SystemExit(f'Missing {source}; pass --download or supply the archive')
    raw = source.read_bytes()
    actual_hash = hashlib.sha256(raw).hexdigest()
    if upstream_hash and actual_hash != upstream_hash:
        raise SystemExit('Unexpected upstream SHA256; refusing to package')
    if not upstream_hash:
        print(f'[INFO] {source.name} SHA256: {actual_hash}')
    files = {}
    with tarfile.open(fileobj=io.BytesIO(raw), mode='r:gz') as tar:
        for item in ['yamabiko', 'LICENSE', 'NOTICE', 'THIRD-PARTY-LICENSES.txt']:
            member = tar.getmember(name + '/' + item)
            if not member.isfile() or not 0 < member.size <= 64 << 20:
                raise SystemExit('Unexpected upstream archive entry')
            exe = item == 'yamabiko'
            dest = 'usr/bin/' if exe else 'usr/share/doc/yamabiko/'
            files[dest + item] = (tar.extractfile(member).read(), 0o755 if exe else 0o644)
    package('yamabiko', version + '-1', 'Section: net\nLicense: PolyForm-Noncommercial-1.0.0\n'
            'Description: Official yamabiko client', files, {'prerm': 'core-prerm', 'postinst': 'core-postinst'})


def app(core_url=None, version=APP_VERSION, catalog=None):
    files = {}
    for path in sorted((ROOT / 'root').rglob('*')):
        if path.is_file():
            name = path.relative_to(ROOT / 'root').as_posix()
            executable = name.startswith(('etc/init.d/', 'usr/libexec/'))
            files[name] = (path.read_text(encoding='utf8').encode(), 0o755 if executable else 0o644)
    if core_url:
        import re
        if not re.fullmatch(r'https://[a-zA-Z0-9.-]+(?::443)?(?:/[a-zA-Z0-9._~/-]*)?', core_url):
            raise SystemExit('--core-url requires an HTTPS directory, without credentials, query or fragment')
        files['usr/share/tsubasa/core-source'] = ((core_url.rstrip('/') + '\n').encode(), 0o644)
    with tempfile.TemporaryDirectory() as temp:
        exe = Path(temp) / 'tsubasa'
        env = dict(os.environ, CGO_ENABLED='0', GOOS='linux', GOARCH=GO_ARCH)
        env.pop('GOAMD64', None)
        flags = '-s -w -X main.appVersion=' + version
        if catalog:
            flags += ' -X main.releasePins=' + ','.join(f'{v}:{d}' for v, d in catalog.items())
        subprocess.run(['go', 'build', '-trimpath', '-buildvcs=false', '-ldflags=' + flags,
                        '-o', str(exe), './backend'], cwd=ROOT, env=env, check=True)
        files['usr/libexec/rpcd/tsubasa'] = (exe.read_bytes(), 0o755)
    package('luci-app-tsubasa', version, 'Section: luci\nDepends: luci-base, rpcd, uci, ubus, procd\n'
            'Require-User: tsubasa:tsubasa\nDescription: LuCI standalone yamabiko manager',
            files, {k: k for k in ['postinst', 'prerm', 'postrm']})


if __name__ == '__main__':
    parser = argparse.ArgumentParser()
    parser.add_argument('target', choices=['app', 'core', 'all'], default='all', nargs='?')
    parser.add_argument('--download', action='store_true', help='download the pinned archive if missing')
    parser.add_argument('--core-url', help='HTTPS directory publishing both pinned core IPKs')
    args = parser.parse_args()
    if args.target != 'core':
        app(args.core_url)
    if args.target != 'app':
        for version, digest in CORE_RELEASES.items():
            core(version, digest, args.download)
    names = [f'luci-app-tsubasa_{APP_VERSION}_{OPKG_ARCH}.ipk']
    names.extend(f'yamabiko_{version}-1_{OPKG_ARCH}.ipk' for version in CORE_RELEASES)
    sums = ''.join(f'{hashlib.sha256(path.read_bytes()).hexdigest()}  {path.name}\n'
                   for path in (DIST / n for n in names) if path.is_file())
    (DIST / 'SHA256SUMS').write_text(sums, encoding='ascii', newline='\n')
