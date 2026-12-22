import io
import json
from pathlib import Path
import tarfile
import unittest

DIST = Path(__file__).resolve().parents[1] / 'dist'


def unpack(data):
    with tarfile.open(fileobj=io.BytesIO(data), mode='r:gz') as tar:
        return {m.name.removeprefix('./'): (m.mode, tar.extractfile(m).read() if m.isfile() else None)
                for m in tar.getmembers()}


class Packages(unittest.TestCase):
    def check_ipk(self, name, binary):
        outer = unpack((DIST / name).read_bytes())
        self.assertEqual(outer['debian-binary'][1], b'2.0\n')
        control = unpack(outer['control.tar.gz'][1])
        for script, (mode, data) in control.items():
            self.assertNotIn(b'\r', data)
            if script != 'control':
                self.assertEqual(mode, 0o755)
        self.assertIn(b'Architecture: x86_64', control['control'][1])
        files = unpack(outer['data.tar.gz'][1])
        mode, exe = files[binary]
        self.assertEqual(mode, 0o755)
        self.assertEqual(exe[:6], b'\x7fELF\x02\x01')
        self.assertEqual(exe[18:20], b'\x3e\x00')
        return files

    def test_manifest(self):
        import hashlib
        manifest = (DIST / 'SHA256SUMS').read_bytes()
        self.assertNotIn(b'\r', manifest)
        names = ['luci-app-tsubasa_0.5.0-1_x86_64.ipk', 'yamabiko_1.0.0-rc.2.5-1_x86_64.ipk', 'yamabiko_310.29-1_x86_64.ipk', 'yamabiko_301.01-1_x86_64.ipk']
        expected = ''.join(f'{hashlib.sha256((DIST / n).read_bytes()).hexdigest()}  {n}\n' for n in names)
        self.assertEqual(manifest.decode('ascii'), expected)

    def test_manager(self):
        files = self.check_ipk('luci-app-tsubasa_0.5.0-1_x86_64.ipk', 'usr/libexec/rpcd/tsubasa')
        self.assertEqual(files['usr/libexec/rpcd'], (0o755, None))
        self.assertEqual(files['etc/init.d/tsubasa'][0], 0o755)
        for asset in ['view/tsubasa.js', 'tsubasa/insights.js', 'tsubasa/link.js', 'tsubasa/style.css']:
            self.assertIn('www/luci-static/resources/' + asset, files)
        self.assertNotIn('etc/config/tsubasa', files)
        for name, (_, data) in files.items():
            self.assertNotIn('openclash', name)
            if name.endswith('.json'):
                json.loads(data)
        acl = json.loads(files['usr/share/rpcd/acl.d/luci-app-tsubasa.json'][1])['luci-app-tsubasa']
        self.assertEqual(files['usr/libexec/tsubasa-hook'][0], 0o755)
        self.assertIn('usr/share/tsubasa/adapter.rb', files)
        self.assertEqual(acl['read'], {'ubus': {'tsubasa': ['status', 'clashInfo', 'routeCheck', 'coreInfo', 'library']}})
        self.assertEqual(set(acl['write']['ubus']['tsubasa']),
                         {'service','save','rollbackPreview','rollback','purge','clashPreview','clashApply','clashDisable','exitCheck','coreInstall','profile','coreFetch','appCheck','appInstall'})

    def test_core(self):
        for ver in ('1.0.0-rc.2.5', '301.01','310.29'):
            self.check_core(ver)

    def check_core(self, ver):
        files = self.check_ipk(f'yamabiko_{ver}-1_x86_64.ipk', 'usr/bin/yamabiko')
        for doc in ('LICENSE', 'NOTICE', 'THIRD-PARTY-LICENSES.txt'):
            self.assertIn('usr/share/doc/yamabiko/' + doc, files)


if __name__ == '__main__':
    unittest.main()
