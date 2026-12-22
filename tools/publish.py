"""GitHub Actions release publisher. No upstream executable is run during packaging."""
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import sys

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
import build

REPO = 'hurried9326/luci-yamabiko'
UPSTREAM = 'AFK-in-RL/yamabiko'
VERSION = re.compile(r'[0-9]{1,6}(?:\.[0-9]{1,6}){1,3}')
PREFIX = 'yamabiko-v'


def gh(*args):
    return subprocess.check_output(['gh', *args], text=True)


def digest(asset):
    value = asset.get('digest') or ''
    if not re.fullmatch(r'sha256:[0-9a-f]{64}', value) or asset['state'] != 'uploaded':
        raise ValueError('Release asset without a verified SHA256')
    return value[7:]


def latest():
    release = json.loads(gh('api', f'repos/{UPSTREAM}/releases/latest'))
    tag = release['tag_name']
    v = tag.removeprefix('v')
    if not VERSION.fullmatch(v) or tag != 'v' + v or release['draft'] or release['prerelease']:
        raise ValueError('Unexpected upstream version')
    name = f'yamabiko-{v}-linux-amd64.tar.gz'
    asset, = (a for a in release['assets'] if a['name'] == name)
    if asset['size'] > 64 << 20:
        raise ValueError('Oversized upstream archive')
    return v, digest(asset)


def releases():
    pages = json.loads(gh('api', '--paginate', '--slurp', f'repos/{REPO}/releases?per_page=100'))
    return {r['tag_name']: r for page in pages for r in page if not r['draft'] and not r['prerelease']}


def order(v):
    return (0,) if v == '1.0.0-rc.2.5' else tuple(map(int, v.split('.')))


def existing_pins(published):
    pins = {}
    for tag, r in published.items():
        v = tag.removeprefix(PREFIX)
        if tag != PREFIX + v or not (VERSION.fullmatch(v) or v in build.CORE_RELEASES):
            continue
        asset, = (a for a in r['assets'] if a['name'] == f'yamabiko_{v}-1_x86_64.ipk')
        pins[v] = digest(asset)
    return pins


def publish(tag, path, notes, is_app):
    if not 0 < path.stat().st_size <= 8 << 20:
        raise ValueError('Package outside updater size limits')
    checksum = hashlib.sha256(path.read_bytes()).hexdigest()
    sums = path.with_suffix('.ipk.sha256')
    sums.write_text(f'{checksum}  {path.name}\n', encoding='ascii', newline='\n')
    print(f'Publishing {tag}: {path.name}', flush=True)
    gh('release', 'create', tag, str(path), str(sums), '--repo', REPO, '--target', os.environ['GITHUB_SHA'],
       '--title', tag, '--notes', notes, '--latest=' + str(is_app).lower())
    return checksum


def main():
    if os.environ['GITHUB_REPOSITORY'] != REPO or os.environ['GITHUB_REF'] != 'refs/heads/main':
        raise SystemExit('Release publication restricted to main')
    published = releases()
    pins = existing_pins(published)
    sources = dict(build.CORE_RELEASES)
    version, sha = latest()
    if version in sources and sources[version] != sha:
        raise ValueError('Upstream replaced a pinned archive')
    sources[version] = sha
    for v, upstream_hash in sources.items():
        if v in pins:
            continue
        build.core(v, upstream_hash, True)
        path = build.DIST / f'yamabiko_{v}-1_x86_64.ipk'
        notes = (f'OpenWrt x86_64 / opkg · [yamabiko v{v}](https://github.com/{UPSTREAM}/releases/tag/v{v})\n\n'
                 'PolyForm Noncommercial 1.0.0. LICENSE and NOTICE included. Check server compatibility before switching.\n\n'
                 f'Upstream SHA256: `{upstream_hash}`')
        pins[v] = publish(PREFIX + v, path, notes, False)
    pins = dict(sorted(pins.items(), key=lambda item: order(item[0])))
    marker = 'Core catalog: ' + hashlib.sha256(json.dumps(pins).encode()).hexdigest()
    apps = [r for tag, r in published.items() if tag.startswith('luci-v')]
    previous = max(apps, key=lambda a: a['published_at'], default={})
    if os.environ['GITHUB_EVENT_NAME'] == 'schedule' and marker in (previous.get('body') or ''):
        print('No new yamabiko version')
        return
    # Reserve revision 1 for local builds. A rerun never overwrites an existing release.
    app_version = build.APP_VERSION.split('-')[0] + '-' + str(int(os.environ['GITHUB_RUN_NUMBER']) + 1)
    tag = 'luci-v' + app_version
    if tag in published:
        return
    if gh('api', f'repos/{REPO}/commits/main', '--jq', '.sha').strip() != os.environ['GITHUB_SHA']:
        raise SystemExit('Not publishing an obsolete commit as latest')
    build.app(version=app_version, catalog=pins)
    package = build.DIST / f'luci-app-tsubasa_{app_version}_x86_64.ipk'
    notes = 'LuCI · x86_64 / opkg. Available yamabiko IPKs:\n\n' + '\n'.join(
        f'- [{v}](https://github.com/{REPO}/releases/tag/{PREFIX}{v})' for v in reversed(pins))
    publish(tag, package, notes + '\n\n' + marker, True)


if __name__ == '__main__':
    main()
