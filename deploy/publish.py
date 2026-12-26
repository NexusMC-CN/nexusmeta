#!/usr/bin/env python3
"""Linux local-filesystem publisher. Run as the sole owner of the deployment tree."""
import argparse
import fcntl
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import tempfile
import time
import uuid

ID = r"[a-f0-9]{64}"


def regular(path):
    if path.is_symlink() or not path.is_file():
        raise ValueError(f"not a regular file: {path}")
    return path.read_bytes()


def verify(tree):
    idx = json.loads(regular(tree / 'v1/index.json'))
    sid = idx['snapshotId']
    if (idx['schemaVersion'] != 1 or not re.fullmatch(ID, sid)
            or idx['manifestUrl'] != f'/v1/snapshots/{sid}/manifest.json'):
        raise ValueError('invalid index')
    base = tree / 'v1/snapshots' / sid
    mb = regular(base / 'manifest.json')
    if hashlib.sha256(mb).hexdigest() != sid:
        raise ValueError('manifest checksum')
    manifest = json.loads(mb)
    if manifest['schemaVersion'] != 1 or not 0 < len(manifest['files']) <= 1024:
        raise ValueError('invalid manifest')
    expected = {'manifest.json'}
    total = 0
    for entry in manifest['files']:
        p = entry['path']
        # Nginx exposes exactly these protocol classes, never arbitrary files.
        if not re.fullmatch(r'(catalogs/[a-z]+(?:-[a-z]+)*\.json|sources/[a-z]+(?:-[a-z]+)*/[0-9]+\.(json|xml|txt)|(resources|installations)/' + ID + r'\.json)', p):
            raise ValueError('invalid public path')
        if p in expected:
            raise ValueError('duplicate path')
        expected.add(p)
        body = regular(base / p)
        total += len(body)
        if total > 64 << 20 or len(body) != entry['size'] or hashlib.sha256(body).hexdigest() != entry['sha256']:
            raise ValueError('file checksum/size')
    actual = set()
    for p in tree.rglob('*'):
        if p.is_symlink() or not (p.is_file() or p.is_dir()):
            raise ValueError('link or special file')
        if p.is_file():
            actual.add(p.relative_to(tree).as_posix())
    wanted = {f'v1/snapshots/{sid}/{p}' for p in expected} | {'v1/index.json', 'v1/status.json'}
    if actual != wanted:
        raise ValueError('unexpected or missing export files')
    json.loads(regular(tree / 'v1/status.json'))
    return sid


def durable(tree):
    for p in tree.rglob('*'):
        if p.is_file():
            with p.open('rb') as f:
                os.fsync(f.fileno())
    for p in sorted([tree] + [p for p in tree.rglob('*') if p.is_dir()], key=lambda p: len(p.parts), reverse=True):
        syncdir(p)


def syncdir(p):
    fd = os.open(p, os.O_RDONLY | os.O_DIRECTORY)
    try:
        os.fsync(fd)
    finally:
        os.close(fd)


def switch(root, target):
    link = root / ('.current-' + uuid.uuid4().hex)
    try:
        link.symlink_to(target)
        os.replace(link, root / 'current')
        syncdir(root)
    finally:
        link.unlink(missing_ok=True)


def release(root, tree):
    sid = verify(tree)
    target = root / 'public/v1/snapshots' / sid
    source = tree / 'v1/snapshots' / sid
    if target.exists():
        # Never overwrite an immutable URL, even when a previous run failed.
        old = {p.relative_to(target): regular(p) for p in target.rglob('*') if not p.is_dir()}
        new = {p.relative_to(source): regular(p) for p in source.rglob('*') if not p.is_dir()}
        if old != new:
            raise ValueError('existing snapshot differs')
    else:
        os.rename(source, target)
        syncdir(target.parent)
    rid = uuid.uuid4().hex
    dest = root / 'releases' / rid
    dest.mkdir(mode=0o755)
    for name in ('index.json', 'status.json'):
        shutil.copyfile(tree / 'v1' / name, dest / name)
        os.chmod(dest / name, 0o644)
    # Nginx ETags use seconds + size. Give every publication a distinct mtime,
    # including same-size rapid updates; rollback reuses the original bytes/tag.
    stamp = max(int(time.time()), max((int(p.stat().st_mtime) + 1 for p in (root / 'releases').glob('*/index.json') if p.parent != dest), default=0))
    for p in dest.iterdir():
        os.utime(p, (stamp, stamp))
    durable(dest)
    syncdir(dest.parent)
    return 'releases/' + rid


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--root', required=True)
    parser.add_argument('--check', help='executable origin smoke-check; nonzero restores previous entry')
    sub = parser.add_subparsers(dest='action', required=True)
    pub = sub.add_parser('publish')
    pub.add_argument('--binary', required=True)
    pub.add_argument('--data', required=True)
    back = sub.add_parser('rollback')
    back.add_argument('release', help='32 hex release ID printed by a successful publish')
    args = parser.parse_args()
    os.umask(0o022)
    root = Path(os.path.abspath(args.root))
    for p in [root] + list(root.parents):
        if p.is_symlink():
            raise ValueError('deployment root must not contain symlinks')
    root.mkdir(mode=0o755, parents=True, exist_ok=True)
    for name in ('state', 'releases', 'public', 'public/v1', 'public/v1/snapshots'):
        p = root / name
        if p.is_symlink():
            raise ValueError('managed directory is a symlink')
        p.mkdir(mode=0o700 if name == 'state' else 0o755, exist_ok=True)
        if name == 'state':
            p.chmod(0o700)
    with (root / 'state/publish.lock').open('a') as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        current = root / 'current'
        previous = os.readlink(current) if current.is_symlink() else None
        if current.exists() and previous is None:
            raise ValueError('current must be a managed link')
        with tempfile.TemporaryDirectory(prefix='stage-', dir=root / 'state') as tmp:
            tree = Path(tmp) / 'export'
            if args.action == 'publish':
                data = Path(args.data).resolve()
                if data == root or data in root.parents or root in data.parents:
                    raise ValueError('private data and deployment trees must be disjoint')
                subprocess.run([os.path.abspath(args.binary), 'export', '--data', str(data), '--out', str(tree)], check=True, timeout=600, stdout=subprocess.DEVNULL)
                verify(tree)  # complete export verification before any public change
                for p in tree.rglob('*'):
                    os.chmod(p, 0o755 if p.is_dir() else 0o644)
                durable(tree)
                target = release(root, tree)
            else:
                if not re.fullmatch(r'[a-f0-9]{32}', args.release):
                    raise ValueError('invalid release ID')
                target = 'releases/' + args.release
                tree.mkdir()
                (tree / 'v1').mkdir()
                for name in ('index.json', 'status.json'):
                    shutil.copyfile(root / target / name, tree / 'v1' / name)
                sid = json.loads(regular(tree / 'v1/index.json'))['snapshotId']
                if not re.fullmatch(ID, sid):
                    raise ValueError('invalid snapshot ID')
                shutil.copytree(root / 'public/v1/snapshots' / sid, tree / 'v1/snapshots' / sid, symlinks=True)
                verify(tree)
            try:
                switch(root, target)
                if args.check:
                    subprocess.run([os.path.abspath(args.check)], check=True, timeout=60, stdout=subprocess.DEVNULL)
            except BaseException:
                if previous:
                    switch(root, previous)
                else:
                    current.unlink(missing_ok=True)
                    syncdir(root)
                raise
            print(target.split('/')[-1])


if __name__ == '__main__':
    main()
