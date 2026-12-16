"""Loopback-only bridge for the two fixed Docker Desktop demonstrations."""
import asyncio
import hashlib
from itertools import combinations
import json
import os
from pathlib import Path
import re
import ssl
import subprocess
import time
from urllib.parse import quote

from aiohttp import web, ClientSession, ClientTimeout, ClientError
from lan_smoke import settings

ROOT = Path(os.environ['LOCALAPPDATA']) / 'hydra-lan'
MAIN = settings(ROOT / 'gateway.env')['URL']
TLS = ssl.create_default_context(cafile=str(ROOT / 'ca.pem'))
READS = set("cluster/state cluster/nodes files events policies pools tiers spare/status recovery/status recovery/lab metrics security/status".split())

from docker_guard import docker, require, inspect_project

class Trial:
    def __init__(self, name, port, targets):
        self.name = name
        self.project = 'hydra-drill-' + name
        self.port = str(port)
        self.url = 'http://127.0.0.1:' + self.port
        self.presets = {''.join(n[-1] for n in group):group for group in
                        combinations(('node2','node3','node4','node5'),len(targets))}
        self.default = next(iter(self.presets))
        self.lock = asyncio.Lock()
        self.session_lock = asyncio.Lock()
        self.token = None
        self.checked = 0
        self.path = ROOT / (name + '-run.json')
        self.run = json.loads(self.path.read_text()) if self.path.exists() else {}

    @property
    def targets(self):
        return self.presets[self.run.get('preset', self.default)]

    async def inspect(self):
        names = ('gateway','node1','node2','node3','node4','node5','node6')
        items = await inspect_project(self.project, names)
        gateway = items['gateway']
        require(gateway['NetworkSettings']['Ports'].get('8443/tcp') ==
                [{'HostIp': '127.0.0.1', 'HostPort': self.port}])
        node = items['node1']
        env = dict(v.split('=', 1) for v in node['Config']['Env'])
        require(node['State']['Running'] and node['Config']['Labels'].get('hydra.disposable') == 'true'
                and env.get('HYDRA_FAULT_LAB') == 'isolated' and env.get('HYDRA_URL') == self.url)
        return items, env['DFS_ADMIN_PASSWORD']

    async def headers(self, client):
        async with self.session_lock:
            if not self.token or time.monotonic() - self.checked > 1:
                nodes, password = await self.inspect()
                if not self.token or self.identity != nodes['node1']['Id']:
                    async with client.post(self.url + '/v1/auth/login', allow_redirects=False,
                            json={'username':'admin', 'password':password}) as res:
                        require(res.status == 200, 'Trial authentication failed')
                        self.token = (await res.json())['token']
                        self.identity = nodes['node1']['Id']
                self.checked = time.monotonic()
            return {'Authorization': 'Bearer ' + self.token}

    async def open(self, client, path, data=None):
        for _ in range(2):
            headers = await self.headers(client)
            if data:
                headers['X-Object-Version'] = '0'
            res = await client.request('GET' if data is None else 'POST', self.url + '/v1/' + path,
                                       allow_redirects=False, headers=headers, data=data)
            if res.status != 401:
                return res
            res.close()
            self.token = None
        raise web.HTTPBadGateway()

    async def call(self, client, path, data=None):
        async with await self.open(client, path, data) as res:
            require(res.status in (200,201), 'Trial rejected ' + path.split('?')[0] + '. Check peer health and retry.')
            return await res.json() if data is None else await res.read()

    async def ready(self, client):
        nodes = await self.call(client, 'cluster/state')
        return {n['id'] for n in nodes if n['status']=='UP'} == {'node'+str(i) for i in range(1,7)}

    async def baseline(self, client):
        nodes = await self.call(client, 'cluster/state')
        require(await self.ready(client) and any(n['id']=='node6' and n['isSpare'] for n in nodes),
                'All peers and the standby spare must be available')
        key = self.run['key']
        files = await self.call(client, 'files')
        f = next((f for f in files if f['key']==key), None)
        require(f and f['policy']=='rs-3-2' and f['cid']==self.run['sha']
                and [s['index'] for s in f['shards']] == list(range(5))
                and {s['nodeId'] for s in f['shards'] if not s.get('corrupted')} ==
                    {'node1','node2','node3','node4','node5'}, 'Prepare a fresh RS 3+2 placement')
        async with await self.open(client, 'files/'+key) as res:
            require(res.status==200 and hashlib.sha256(await res.read()).hexdigest()==self.run['sha'],
                    'Baseline digest mismatch')

    def save(self, phase):
        self.run['phase'] = phase
        tmp = self.path.with_suffix('.tmp')
        tmp.write_text(json.dumps(self.run))
        tmp.replace(self.path)

    async def operate(self, client, action, preset, delay):
        items, _ = await self.inspect()
        down = [n for n in self.targets if not items[n]['State']['Running']]
        if action=='fail':
            if len(down)==len(self.targets):
                return
            require(not down and self.run.get('phase')=='ready', 'Prepare Trial first')
            await self.baseline(client)
            config = await self.call(client, 'recovery/delay'+('?seconds='+delay if delay else ''), b'')
            self.run.update(preset=preset, seconds=json.loads(config)['seconds'], stopped={})
            self.save('pending')
            await docker('kill', *(items[n]['Id'] for n in self.targets))
            items, _ = await self.inspect()
            require(all(not items[n]['State']['Running'] for n in self.targets), 'Check target state')
            self.run['stopped'] = {n:items[n]['State']['FinishedAt'] for n in self.targets}
            self.save('failed')
            return
        if down:
            await docker('start', *(items[n]['Id'] for n in down))
        for _ in range(45):
            if await self.ready(client):
                break
            await asyncio.sleep(1)
        else:
            require(False, 'Waiting for all six peers. Check the trial and retry.')
        if action=='restore':
            self.save('restored')
            return
        if not down and self.run.get('phase')=='ready':
            journal = await self.call(client, 'recovery/lab')
            if any(e.get('key')==self.run['key'] and e['kind']=='placed' for e in journal):
                try:
                    await self.baseline(client)
                    return
                except web.HTTPConflict:
                    pass  # A separate drill may have moved this placement.
        self.save('preparing')
        if action == 'prepare':
            await self.call(client, 'recovery/prepare', b'')
            payload = os.urandom(256*1024)
            key = 'trial-' + self.name + '-' + os.urandom(6).hex() + '.bin'
            await self.call(client, 'files?key='+key+'&policy=rs-3-2', payload)
            self.run = {'key':key,'sha':hashlib.sha256(payload).hexdigest()}
        await self.baseline(client)
        self.save('ready')


TRIALS = {'one': Trial('one',25443,('node2',)), 'two': Trial('two',25445,('node2','node3'))}

async def authorize(client, auth):
    if not auth.startswith('Bearer '):
        raise web.HTTPUnauthorized()
    async with client.get(MAIN+'/v1/auth/me', ssl=TLS, headers={'Authorization':auth},
                          allow_redirects=False, timeout=8) as res:
        if res.status==401:
            raise web.HTTPUnauthorized()
        if res.status!=200 or (await res.json()).get('role')!='admin':
            raise web.HTTPForbidden()


@web.middleware
async def errors(request, handler):
    try:
        return await handler(request)
    except (ClientError, TimeoutError, subprocess.SubprocessError, OSError):
        raise web.HTTPBadGateway(text='{"error":"Check trial connectivity and Docker Desktop"}',
                                 content_type='application/json')


async def handle(request):
    trial = TRIALS.get(request.match_info['trial'])
    if not trial:
        raise web.HTTPForbidden()
    client = request.app[CLIENT]
    auth = request.headers.get('Authorization','')
    await authorize(client, auth)
    route = request.match_info['route']
    if request.can_read_body:
        raise web.HTTPBadRequest()
    if route.startswith('control/'):
        action = route[8:]
        preset = request.query.get('preset',trial.default)
        delay = request.query.get('seconds','')
        if request.query_string and (action!='fail' or preset not in trial.presets
                or not re.fullmatch(r'preset=[2-5]{1,2}(&seconds=(1[5-9]|2[0-9]|30))?',request.query_string)):
            raise web.HTTPBadRequest()
        if action not in ('status','prepare','fail','restore') or request.method != (
                'GET' if action=='status' else 'POST'):
            raise web.HTTPBadRequest()
        if action!='status':
            if trial.lock.locked():
                raise web.HTTPConflict()
            async with trial.lock:
                ok = False
                try:
                    await trial.operate(client, action, preset, delay)
                    ok = True
                finally:
                    with (ROOT/'trial-actions.jsonl').open('a') as log:
                        print(json.dumps(dict(at=time.time(),trial=trial.name,action=action,
                                              targets=trial.targets,success=ok)),file=log)
        return web.json_response({**trial.run,'busy':trial.lock.locked(),'presets':list(trial.presets)})
    if not route.startswith('v1/') or request.method!='GET':
        raise web.HTTPForbidden()
    path = route[3:]
    if path not in READS:
        key = path[6:]
        if key=='versions' or not path.startswith('files/') or not key or '/' in key or '\\' in key or key in ('.','..'):
            raise web.HTTPForbidden()
        path = 'files/' + quote(key,safe='')
    if request.query_string and not (path=='files' and re.fullmatch(r'limit=[0-9]+', request.query_string)):
        raise web.HTTPBadRequest()
    async with await trial.open(client,path) as res:
        if 300 <= res.status < 400:
            raise web.HTTPBadGateway()
        out = web.StreamResponse(status=res.status, headers={k:res.headers[k] for k in
              ('Content-Type','Content-Disposition','X-Content-CID','X-Object-Version') if k in res.headers})
        if path.startswith('files/') and path!='files/versions':
            out.headers['Content-Type']='application/octet-stream'
            out.headers['Content-Disposition']='attachment'
        await out.prepare(request)
        check = time.monotonic()+15
        async for data in res.content.iter_any():
            if time.monotonic()>=check:
                try:
                    await authorize(client,auth)
                except web.HTTPException:
                    break
                check = time.monotonic()+15
            try:
                await out.write(data)
            except ConnectionResetError:
                break
        return out


CLIENT = web.AppKey('client',ClientSession)


async def session(app):
    async with ClientSession(timeout=ClientTimeout(total=None,sock_connect=6,sock_read=90)) as client:
        app[CLIENT] = client
        yield


if __name__=='__main__':
    app = web.Application(middlewares=[errors])
    app.cleanup_ctx.append(session)
    app.router.add_route('*','/trials/{trial}/{route:.*}',handle)
    web.run_app(app,host='127.0.0.1',port=25449,access_log=None,print=None)
