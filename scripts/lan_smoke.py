"""Exercise two independent clients without printing credentials or JWTs."""
from concurrent.futures import ThreadPoolExecutor
import hashlib
import os
from pathlib import Path
import ssl
import sys
import time
from urllib.request import Request, ProxyHandler, HTTPSHandler, build_opener
from urllib.error import HTTPError
import json
import uuid


def settings(path):
    return dict(line.split("=", 1) for line in path.read_text().splitlines() if line)


class Gateway:
    def __init__(self, folder):
        self.url = settings(folder / 'gateway.env')['URL']
        self.credentials = settings(folder / 'storage.env')
        context = ssl.create_default_context(cafile=str(folder / "ca.pem")) if self.url.startswith("https:") else None
        self.client = build_opener(ProxyHandler({}), HTTPSHandler(context=context))
        self.tokens = {}

    def call(self, path, role=None, data=None, method=None, expected=(200,), version=None):
        headers = {}
        if role:
            headers['Authorization'] = 'Bearer ' + self.tokens[role]
        if isinstance(data, dict):
            data = json.dumps(data).encode()
            headers['Content-Type'] = 'application/json'
        elif data is not None:
            headers['Content-Type'] = 'application/octet-stream'
        if version is not None:
            headers['X-Object-Version'] = str(version)
        req = Request(self.url + path, data, headers, method=method)
        try:
            response = self.client.open(req, timeout=330)
        except HTTPError as error:
            response = error
        with response:
            payload = response.read()
            if response.status not in expected:
                raise RuntimeError(f'{path} returned {response.status}, expected {expected}')
            if response.status >= 400:
                return response.status
            if response.headers.get_content_type() == 'application/json':
                return json.loads(payload)
            return payload

    def login(self, role):
        password = self.credentials['DFS_' + role.upper() + '_PASSWORD']
        self.tokens[role] = self.call('/v1/auth/login', data=dict(username=role, password=password))['token']


def smoke(gateway):
    call = gateway.call
    call('/healthz')
    call('/metrics', expected=(404,))
    call('/v1/events', expected=(401,))
    for role in ['writer', 'reader', 'admin']:
        gateway.login(role)
    for role in ('reader', 'writer'):
        call('/v1/cluster/state', role, expected=(403,))
        call('/v1/security/status', role, expected=(403,))
    nodes = call('/v1/cluster/state', 'admin')
    print('Nodes:', [(n['id'], n['status'], n['isSpare']) for n in nodes])
    if len(nodes) != 6 or any(n['status'] != 'UP' for n in nodes) or sum(n['isSpare'] for n in nodes) != 1:
        raise RuntimeError('Expected five active nodes and one spare')
    call('/v1/network', 'writer', expected=(403,))
    key = 'check-' + uuid.uuid4().hex
    call('/v1/files?key=' + key, 'reader', b'readonly', expected=(403,))
    data = os.urandom(131072)
    digest = hashlib.sha256(data).digest()

    def upload(name):
        call('/v1/files?key=' + name, 'writer', data, expected=(200, 201), version=0)

    def download(name):
        if hashlib.sha256(call('/v1/files/' + name, 'reader')).digest() != digest:
            raise RuntimeError('SHA-256 mismatch')

    names = [key, key + '-copy']
    with ThreadPoolExecutor(3) as pool:
        list(pool.map(upload, names))
        list(pool.map(download, [key, key, names[1]]))
    call('/v1/files?key=' + key, 'writer', b'stale', expected=(409,), version=0)
    for name in names:
        path = '/v1/files/' + name
        call(path + '/manifest', 'reader', expected=(403,))
        manifest = call(path + '/manifest', 'admin')
        holders = {s['nodeId'] for s in manifest['shards']}
        if len(holders) != 5:
            raise RuntimeError('Unexpected RS placement')
        print('SHA-256 matched. Shard holders:', sorted(holders))
        call(path, 'reader', method='DELETE', expected=(403,))
        call(path, 'writer', method='DELETE', version=manifest['version'])


if __name__ == '__main__':
    gateway = Gateway(Path(sys.argv[1]))
    if '--health' in sys.argv:
        for attempt in range(15):
            try:
                gateway.call('/healthz')
                gateway.call('/objects')
                break
            except (OSError, RuntimeError):
                if attempt == 14:
                    raise
                time.sleep(2)
    else:
        smoke(gateway)
