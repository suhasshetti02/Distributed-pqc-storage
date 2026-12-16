"""Single LAN demo. No proxy, user-provided container names or service credentials."""
import asyncio
import hashlib
import json
import os
from pathlib import Path
import re
import secrets
import time

from aiohttp import web
from lan_smoke import Gateway
from docker_guard import docker, require, inspect_project

PROJECT = 'hydra-showcase'
ROOT = Path(os.environ['LOCALAPPDATA']) / PROJECT
SERVICES = ('gateway', 'node1', 'node2', 'node3', 'node4', 'node5', 'node6')
ELIGIBLE = SERVICES[2:6]
STATE = ROOT / 'demo-run.json'
RUN = json.loads(STATE.read_text()) if STATE.exists() else {}
LOCK = asyncio.Lock()
usage = {}
sample = None
revision = secrets.token_hex(16)


def save():
    tmp = STATE.with_suffix('.tmp')
    tmp.write_text(json.dumps(RUN))
    tmp.replace(STATE)


async def inspect(url):
    items = await inspect_project(PROJECT, SERVICES)
    gateway = items['gateway']
    require(gateway['NetworkSettings']['Ports'].get('8443/tcp') ==
            [{'HostIp':'127.0.0.1', 'HostPort':'24444'}])
    node = items['node1']
    env = node['Config']['Env']
    require(node['State']['Running'] and node['Config']['Labels'].get('hydra.showcase')=='true'
            and node['Config']['Labels'].get('hydra.disposable')=='true'
            and 'HYDRA_FAULT_LAB=isolated' in env and 'HYDRA_SHOWCASE=enabled' in env
            and 'HYDRA_URL='+url in env and 'HYDRA_DEMO_RECOVERY_DELAY_SECONDS=20' in env)
    return items


def stopped(items):
    return [n for n in ELIGIBLE if not items[n]['State']['Running']]


async def measure(items, files):
    # Use actual directory bytes including historical shards. Keep the last
    # measurement for a stopped container until it returns.
    global sample
    signature = (tuple((f['key'], f['version']) for f in files),
                 tuple(n for n in SERVICES[1:] if items[n]['State']['Running']))
    if signature == sample:
        return
    async def read(n):
        raw = await docker('exec',items[n]['Id'],'du','-b','-d','1','/data')
        usage[n] = next((int(line.split()[0]) for line in raw.splitlines()
                         if line.split()[-1]==b'/data/shards'),0)
    await asyncio.gather(*(read(n) for n in signature[1]))
    sample = signature


def authenticate(auth):
    if not auth.startswith('Bearer '):
        raise web.HTTPUnauthorized()
    g = Gateway(ROOT)
    g.tokens['admin'] = auth[7:]
    who = g.call('/v1/auth/me','admin',expected=(200,401))
    if who == 401:
        raise web.HTTPUnauthorized()
    if who.get('role')!='admin':
        raise web.HTTPForbidden()
    require(g.call('/v1/security/status','admin').get('faultLab'))
    return g


async def control(g, action, digits):
    async def api(path, data=None):
        return await asyncio.to_thread(g.call,'/v1/'+path,'admin',data)
    items = await inspect(g.url)
    down = stopped(items)
    targets = [n for n in ELIGIBLE if n[-1] in digits]
    if action=='status':
        files=await api('files')
        await measure(items,files)
        return
    if action=='fail':
        require(not set(targets).intersection(down) and len(down)+len(targets)<=2,
                'Only two active holders can be stopped. Restore the others first.')
        nodes = await api('cluster/state')
        up = {n['id'] for n in nodes if n['status']=='UP'}
        require(up==set(SERVICES[1:])-set(down) and any(n['id']=='node6' and n['isSpare'] for n in nodes),
                'Prepare Demo to rearm the spare and verify all peers.')
        require((await api('recovery/status'))['status']!='in_progress','Repair in progress')
        files = await api('files')
        require(any(f['policy']=='rs-3-2' and len(f['shards'])>=5 and
                    {s['nodeId'] for s in f['shards'][:5] if not s.get('corrupted')}==set(SERVICES[1:6])
                    for f in files),'Upload an RS 3+2 file or choose Prepare Demo.')
        await measure(items,files)
        await docker('kill',*(items[n]['Id'] for n in targets))
        items = await inspect(g.url)
        require(set(stopped(items))==set(down+targets),'Check peer status before retrying')
        RUN['stopped']={n:items[n]['State']['FinishedAt'] for n in stopped(items)}
        save()
        return
    if action=='prepare':
        require(not down,'Restore Nodes before preparation')
    start = targets if action=='start' else down
    start = [n for n in start if n in down]
    if start:
        await docker('start',*(items[n]['Id'] for n in start))
    expected = set(SERVICES[1:]) - (set(down)-set(start))
    for _ in range(45):
        nodes = await api('cluster/state')
        if {n['id'] for n in nodes if n['status']=='UP'} == expected:
            break
        await asyncio.sleep(1)
    else:
        require(False,'Waiting for peer reconnection. Check the storage containers.')
    if action!='prepare':
        return
    await api('recovery/prepare',b'')
    data = os.urandom(256*1024)
    key = 'demo-'+secrets.token_hex(6)+'.bin'
    sha = hashlib.sha256(data).hexdigest()
    await asyncio.to_thread(g.call,'/v1/files?key='+key+'&policy=rs-3-2','admin',data,
                            expected=(200,201),version=0)
    f = await api('files/'+key+'/manifest')
    require(f['policy']=='rs-3-2' and f['cid']==sha and len(f['shards'])==5
            and {s['index'] for s in f['shards']}==set(range(5))
            and {s['nodeId'] for s in f['shards']}==set(SERVICES[1:6])
            and any(n['id']=='node6' and n['isSpare'] and n['status']=='UP'
                    for n in await api('cluster/state'))
            and hashlib.sha256(await api('files/'+key)).hexdigest()==sha,
            'Baseline verification failed')
    RUN.clear()
    RUN.update(key=key,sha=sha)
    save()


async def handle(request):
    global revision
    action = request.match_info['action']
    digits = request.query.get('nodes','')
    if request.can_read_body or request.method!=('GET' if action=='status' else 'POST'):
        raise web.HTTPBadRequest()
    if action in ('fail','start'):
        if (not re.fullmatch(r'nodes=[2-5]{1,2}',request.query_string)
                or len(set(digits))!=len(digits) or (action=='start' and len(digits)!=1)):
            raise web.HTTPBadRequest()
    elif request.query_string:
        raise web.HTTPBadRequest()
    g = await asyncio.to_thread(authenticate,request.headers.get('Authorization',''))
    if action!='status':
        require(not LOCK.locked(),'Another operation is running')
        async with LOCK:
            if action=='fail':
                require(request.headers.get('X-Demo-Confirm')==revision+':'+digits,
                        'Confirm the current selection before stopping nodes.')
            revision = secrets.token_hex(16)
            success=False
            try:
                await control(g,action,digits)
                success=True
            finally:
                with (ROOT/'actions.jsonl').open('a') as log:
                    print(json.dumps(dict(at=time.time(),action=action,nodes=digits,success=success)),file=log)
    elif not LOCK.locked():
        await control(g,action,digits)
    return web.json_response({**RUN,'usage':usage,'revision':revision,'busy':LOCK.locked()},
                             headers={'Cache-Control':'no-store'})


@web.middleware
async def errors(request,handler):
    try:
        return await handler(request)
    except (RuntimeError, OSError, TimeoutError):
        raise web.HTTPConflict(text='{"error":"Check demo health and retry."}',content_type='application/json')


if __name__=='__main__':
    app=web.Application(middlewares=[errors])
    app.router.add_route('*','/demo/{action:status|prepare|fail|start|restore}',handle)
    web.run_app(app,host='127.0.0.1',port=25450,access_log=None,print=None)
