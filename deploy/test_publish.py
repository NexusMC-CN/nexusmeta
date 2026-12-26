import hashlib
import importlib.util
import json
import os
import pwd
from pathlib import Path
import shutil
import socket
import subprocess
import tempfile
import threading
import time
import unittest
import urllib.error
import urllib.request

HERE = Path(__file__).resolve().parent
spec = importlib.util.spec_from_file_location('publish', HERE / 'publish.py')
publish = importlib.util.module_from_spec(spec)
spec.loader.exec_module(publish)


def fixture(root, value, include_bedrock=False):
    base = root / 'v1/snapshots'
    payload = json.dumps({'version': value}).encode()
    files = {'catalogs/minecraft.json': payload}
    if include_bedrock:
        files['catalogs/bedrock-server.json'] = b'{"provider":"bedrock-server"}'
        files['sources/endstone/0.txt'] = b'# Supported Versions\n'
    manifest = json.dumps({'schemaVersion': 1, 'files': [
        {'path': path, 'size': len(body), 'sha256': hashlib.sha256(body).hexdigest()}
        for path, body in files.items()
    ]}).encode()
    sid = hashlib.sha256(manifest).hexdigest()
    dest = base / sid
    for path, body in files.items():
        target = dest / path
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_bytes(body)
    (dest / 'manifest.json').write_bytes(manifest)
    (root / 'v1/index.json').write_text(json.dumps({'schemaVersion': 1, 'snapshotId': sid, 'manifestUrl': f'/v1/snapshots/{sid}/manifest.json'}))
    (root / 'v1/status.json').write_text('{"ready":true,"ageSeconds":0}')
    return sid


class Publishing(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.work = Path(self.tmp.name)
        self.root = self.work / 'site'
        self.data = self.work / 'data'
        self.sid = fixture(self.data, 'A')
        self.binary = self.work / 'exporter'
        self.binary.write_text('#!/usr/bin/env python3\nimport shutil,sys\nshutil.copytree(sys.argv[sys.argv.index("--data")+1],sys.argv[sys.argv.index("--out")+1])\n')
        self.binary.chmod(0o755)
        self.first = self.runpub().stdout.strip()

    def runpub(self, *extra, check=True, hook=None):
        cmd = ['python3', str(HERE / 'publish.py'), '--root', str(self.root)]
        if hook:
            cmd += ['--check', str(hook)]
        cmd += list(extra) if extra else ['publish', '--binary', str(self.binary), '--data', str(self.data)]
        return subprocess.run(cmd, text=True, capture_output=True, check=check)

    def new(self, value='B', include_bedrock=False):
        shutil.rmtree(self.data)
        return fixture(self.data, value, include_bedrock)

    def test_repeat_publish_and_rollback(self):
        second = self.runpub().stdout.strip()
        self.assertNotEqual(self.first, second)
        self.assertEqual(len(list((self.root / 'public/v1/snapshots').iterdir())), 1)
        self.new()
        third = self.runpub().stdout.strip()
        self.assertEqual(len(list((self.root / 'public/v1/snapshots').iterdir())), 2)
        self.assertNotEqual((self.root / 'releases' / second / 'index.json').stat().st_mtime, (self.root / 'releases' / third / 'index.json').stat().st_mtime)
        self.runpub('rollback', self.first)
        self.assertEqual(os.readlink(self.root / 'current'), 'releases/' + self.first)
        self.assertEqual(len(list((self.root / 'public/v1/snapshots').iterdir())), 2)

    def test_corruption_and_unexpected_file_rejected(self):
        p = self.data / f'v1/snapshots/{self.sid}/catalogs/minecraft.json'
        p.write_text('broken')
        self.assertNotEqual(self.runpub(check=False).returncode, 0)
        self.assertEqual(os.readlink(self.root / 'current'), 'releases/' + self.first)
        self.new()
        (self.data / 'writer.lock').write_text('private')
        self.assertNotEqual(self.runpub(check=False).returncode, 0)
        self.assertEqual(len(list((self.root / 'public/v1/snapshots').iterdir())), 1)

    def test_post_switch_failure_rolls_back(self):
        sid = self.new()
        bad = self.work / 'bad-check'
        bad.write_text('#!/bin/sh\nexit 1\n')
        bad.chmod(0o755)
        self.assertNotEqual(self.runpub(check=False, hook=bad).returncode, 0)
        self.assertEqual(os.readlink(self.root / 'current'), 'releases/' + self.first)
        self.assertTrue((self.root / 'public/v1/snapshots' / sid).is_dir())
        self.runpub()  # retry same immutable snapshot succeeds

    def test_rollback_revalidates_snapshot(self):
        self.new()
        self.runpub()
        p = self.root / f'public/v1/snapshots/{self.sid}/manifest.json'
        p.write_text('{}')
        previous = os.readlink(self.root / 'current')
        self.assertNotEqual(self.runpub('rollback', self.first, check=False).returncode, 0)
        self.assertEqual(os.readlink(self.root / 'current'), previous)

    def test_symlinks_and_lock(self):
        import fcntl
        with (self.root / 'state/publish.lock').open('a') as lock:
            fcntl.flock(lock, fcntl.LOCK_EX)
            self.assertNotEqual(self.runpub(check=False).returncode, 0)
        (self.data / 'secret').symlink_to('/etc/passwd')
        self.assertNotEqual(self.runpub(check=False).returncode, 0)
        self.assertEqual(os.readlink(self.root / 'current'), 'releases/' + self.first)

    def test_real_exporter(self):
        binary = os.getenv('NEXUSMETA_BINARY')
        if not binary:
            self.skipTest('set NEXUSMETA_BINARY to test compiled Go exporter')
        self.binary = Path(binary).resolve()
        self.runpub()
        before = os.readlink(self.root / 'current')
        p = self.data / f'v1/snapshots/{self.sid}/catalogs/minecraft.json'
        p.write_text('corrupt')
        self.assertNotEqual(self.runpub(check=False).returncode, 0)
        self.assertEqual(os.readlink(self.root / 'current'), before)

    def test_real_nginx(self):
        nginx = shutil.which('nginx')
        if not nginx:
            if os.getenv('REQUIRE_NGINX') == '1':
                self.fail('nginx is required')
            self.skipTest('install nginx or set REQUIRE_NGINX=1 to require integration test')
        self.sid = self.new('Bedrock', include_bedrock=True)
        self.first = self.runpub().stdout.strip()
        with socket.socket() as s:
            s.bind(('127.0.0.1', 0))
            port = s.getsockname()[1]
        template = (HERE / 'nginx/nexusmeta.conf').read_text().replace('listen 443 ssl;', f'listen 127.0.0.1:{port};')
        template = '\n'.join(l for l in template.splitlines() if 'ssl_certificate' not in l)
        template = template.replace('/srv/nexusmeta', str(self.root))
        conf = self.work / 'nginx.conf'
        template = ''.join(f'{kind}_temp_path {self.work}/{kind};\n' for kind in ('client_body', 'proxy', 'fastcgi', 'uwsgi', 'scgi')) + template
        user = pwd.getpwuid(os.getuid()).pw_name
        conf.write_text(f'user {user};\npid {self.work}/nginx.pid;\nerror_log {self.work}/error.log;\nevents {{}}\nhttp {{\n{template}\n}}')
        syntax = subprocess.run([nginx, '-t', '-c', str(conf)], capture_output=True, text=True)
        self.assertEqual(syntax.returncode, 0, syntax.stderr)
        proc = subprocess.Popen([nginx, '-c', str(conf), '-g', 'daemon off; master_process off;'], stdout=subprocess.DEVNULL, stderr=subprocess.PIPE)
        self.addCleanup(lambda: (proc.terminate(), proc.wait(timeout=5)))

        def req(path, method='GET', **headers):
            request = urllib.request.Request(f'http://127.0.0.1:{port}{path}', headers=headers, method=method)
            try:
                return urllib.request.urlopen(request, timeout=2)
            except urllib.error.HTTPError as e:
                return e
        for _ in range(100):
            try:
                req('/v1/index.json').close()
                break
            except OSError:
                time.sleep(.02)
        else:
            self.fail('nginx did not start: ' + (self.work / 'error.log').read_text())
        for path, cache in [('/v1/index.json', 'max-age=30'), (f'/v1/snapshots/{self.sid}/manifest.json', 'max-age=31536000')]:
            with req(path) as r:
                self.assertEqual(r.status, 200)
                etag = r.headers['ETag']
                self.assertIn(cache, r.headers['Cache-Control'])
                self.assertEqual(r.headers['Access-Control-Allow-Origin'], '*')
                length = r.headers['Content-Length']
            with req(path, 'HEAD') as r:
                self.assertEqual(r.status, 200)
                self.assertEqual(r.read(), b'')
                self.assertEqual(r.headers['ETag'], etag)
                self.assertEqual(r.headers['Content-Length'], length)
            for method in ('GET', 'HEAD'):
                with req(path, method, **{'If-None-Match': etag}) as r:
                    self.assertEqual(r.code, 304)
                    self.assertEqual(r.read(), b'')
                    self.assertIn(cache, r.headers['Cache-Control'])
                    self.assertEqual(r.headers['Access-Control-Allow-Origin'], '*')
        with req('/v1/status.json') as r:
            self.assertEqual(r.headers['Cache-Control'], 'no-store')
        with req(f'/v1/snapshots/{self.sid}/sources/endstone/0.txt') as r:
            self.assertEqual(r.status, 200)
            self.assertEqual(r.headers['Content-Type'], 'text/plain')
            self.assertEqual(r.headers['X-Content-Type-Options'], 'nosniff')
            self.assertEqual(r.read(), b'# Supported Versions\n')
        for path in ['/writer.lock', '/state/publish.lock', '/current/index.json', '/releases/' + self.first + '/index.json', '/.env', '/v1/.entry-temp', '/v1/snapshots/' + self.sid + '/secret.json', '/v1/snapshots/' + '0'*64 + '/manifest.json']:
            with req(path) as r:
                self.assertEqual(r.code, 404, path)
                self.assertEqual(r.headers['Cache-Control'], 'no-store')
        with req('/v1/index.json', 'POST') as r:
            self.assertEqual(r.code, 405)
            self.assertEqual(r.headers['Cache-Control'], 'no-store')
        with req('/v1/index.json', 'OPTIONS') as r:
            self.assertEqual(r.code, 204)
            self.assertEqual(r.headers['Cache-Control'], 'no-store')
        # A consumer with a virtual clock exercises expiry/revalidation against
        # the real origin without a 31-second wall-clock sleep or claiming CDN QA.
        cache = {}
        def cached_index(now):
            if now < cache.get('until', -1):
                return cache['body']
            headers = {'If-None-Match': cache['etag']} if cache else {}
            with req('/v1/index.json', **headers) as r:
                if r.code != 304:
                    cache['body'] = json.load(r)
                cache['etag'] = r.headers['ETag']
                ttl = int(r.headers['Cache-Control'].split('max-age=')[1].split(',')[0])
                cache['until'] = now + ttl
            return cache['body']
        self.assertEqual(cached_index(0)['snapshotId'], self.sid)
        old = cache['etag']
        stop = threading.Event()
        errors = []

        def reader():
            while not stop.is_set():
                try:
                    with req('/v1/index.json') as r:
                        index = json.load(r)
                    with req(index['manifestUrl']) as r:
                        self.assertEqual(r.code, 200)
                        manifest = json.load(r)
                    for entry in manifest['files']:
                        with req(f"/v1/snapshots/{index['snapshotId']}/{entry['path']}") as r:
                            self.assertEqual(hashlib.sha256(r.read()).hexdigest(), entry['sha256'])
                except Exception as e:
                    errors.append(str(e))
                    break
        thread = threading.Thread(target=reader)
        thread.start()
        self.addCleanup(lambda: (stop.set(), thread.join(timeout=5)))
        new_sid = self.new()
        self.runpub()
        self.assertEqual(cached_index(29)['snapshotId'], self.sid)
        self.assertEqual(cached_index(31)['snapshotId'], new_sid)
        self.assertEqual(cached_index(62)['snapshotId'], new_sid)
        with req('/v1/index.json', **{'If-None-Match': old}) as r:
            self.assertEqual(r.code, 200)
            self.assertNotEqual(r.headers['ETag'], old)
        with req(f'/v1/snapshots/{self.sid}/catalogs/minecraft.json') as r:
            self.assertEqual(r.code, 200)
        self.runpub('rollback', self.first)
        with req('/v1/index.json', **{'If-None-Match': old}) as r:
            self.assertEqual(r.code, 304)
        stop.set()
        thread.join(timeout=5)
        self.assertFalse(thread.is_alive())
        self.assertEqual(errors, [])


if __name__ == '__main__':
    unittest.main()
