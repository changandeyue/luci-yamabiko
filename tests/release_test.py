import json
import os
from pathlib import Path
import sys
import unittest
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
from tools import publish as ci


class ReleaseTests(unittest.TestCase):
    def test_upstream(self):
        asset = {'name': 'yamabiko-320.01-linux-amd64.tar.gz', 'state': 'uploaded',
                 'digest': 'sha256:' + 'a'*64, 'size': 2000}
        r = {'tag_name': 'v320.01', 'assets': [asset], 'draft': False, 'prerelease': False}
        with patch.object(ci, 'gh', side_effect=lambda *args: json.dumps(r)):
            self.assertEqual(ci.latest(), ('320.01', 'a'*64))
            for key, value in [('draft', True), ('prerelease', True), ('tag_name', 'v../bad')]:
                with patch.dict(r, {key: value}), self.assertRaises(ValueError):
                    ci.latest()
            asset['digest'] = None
            with self.assertRaises(ValueError):
                ci.latest()

    @patch.dict(os.environ, GITHUB_REPOSITORY=ci.REPO, GITHUB_REF='refs/heads/main', GITHUB_SHA='test',
                GITHUB_RUN_NUMBER='12', GITHUB_EVENT_NAME='push')
    def test_publish_and_skip_unchanged(self):
        base = ci.build.APP_VERSION.split('-')[0]
        history = {}
        calls = []

        def publish(tag, path, notes, is_app):
            calls.append((tag, is_app))
            history[tag] = {'assets': [{'name': path.name, 'state': 'uploaded', 'digest': 'sha256:' + 'b'*64}],
                            'body': notes, 'published_at': 'test'}
            return 'b'*64

        with patch.object(ci, 'releases', return_value=history), patch.object(ci, 'latest', return_value=('320.01', 'a'*64)), \
                patch.object(ci, 'publish', side_effect=publish), patch.object(ci, 'gh', return_value='test'), \
                patch.object(ci.build, 'core'), patch.object(ci.build, 'app') as app:
            ci.main()
            self.assertEqual(calls[-1], (f'luci-v{base}-13', True))
            self.assertIn(('yamabiko-v320.01', False), calls)
            self.assertEqual(list(app.call_args.kwargs['catalog']), ['1.0.0-rc.2.5', '301.01', '310.29', '320.01'])
            calls.clear()
            with patch.dict(os.environ, GITHUB_EVENT_NAME='schedule', GITHUB_RUN_NUMBER='13'):
                ci.main()
                self.assertEqual(calls, [])
            with patch.dict(os.environ, GITHUB_RUN_NUMBER='14'):
                ci.main()
                self.assertEqual(calls, [(f'luci-v{base}-15', True)])


if __name__ == '__main__':
    unittest.main()
