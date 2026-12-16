import asyncio
import json
import re
import subprocess
from aiohttp import web

def require(ok, message='Trial configuration mismatch'):
    if not ok:
        raise web.HTTPConflict(text=json.dumps({'error': message}), content_type='application/json')


async def docker(*args):
    result = await asyncio.to_thread(subprocess.run, ['docker', *args], capture_output=True,
                                     creationflags=subprocess.CREATE_NO_WINDOW, timeout=45)
    require(result.returncode == 0, 'Docker operation failed. Check the isolated deployment.')
    return result.stdout


async def inspect_project(project, names):
    containers = json.loads(await docker('inspect', '--type', 'container',
        *(project + '-' + n + '-1' for n in names)))
    items = dict(zip(names, containers, strict=True))
    for service, item in items.items():
        labels = item['Config']['Labels']
        require(item['Name'] == '/' + project + '-' + service + '-1'
                and labels.get('com.docker.compose.project') == project
                and labels.get('com.docker.compose.service') == service
                and re.fullmatch('[0-9a-f]{64}', item['Id']))
        if service != 'gateway':
            args = item['Config']['Cmd']
            require('-node-id' in args and args[args.index('-node-id')+1] == service
                    and any(m['Destination'] == '/data' and m.get('Name') ==
                            project + '_data' + service[-1] for m in item['Mounts']))
    return items
