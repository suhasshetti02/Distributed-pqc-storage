"""Filter peers before Docker Desktop NAT. TLS terminates only at Nginx."""
import asyncio
import ipaddress
import socket
import sys


async def forward(reader, writer):
    while chunk := await reader.read(65536):
        writer.write(chunk)
        await writer.drain()


async def main(address, subnet, port, target):
    network = ipaddress.ip_network(subnet)
    slots = asyncio.Semaphore(64)

    async def handle(reader, writer):
        peer, source = writer.get_extra_info("peername")
        upstream = None
        tasks = []
        try:
            if ipaddress.ip_address(peer) not in network or slots.locked():
                return
            async with slots:
                response, upstream = await asyncio.open_connection("127.0.0.1", int(target))
                upstream.write(f"PROXY TCP4 {peer} {address} {source} {port}\r\n".encode("ascii"))
                tasks = [asyncio.create_task(forward(reader, upstream)),
                         asyncio.create_task(forward(response, writer))]
                await asyncio.wait(tasks, return_when=asyncio.FIRST_COMPLETED)
        except OSError:
            pass
        finally:
            for task in tasks:
                task.cancel()
            await asyncio.gather(*tasks, return_exceptions=True)
            writer.close()
            if upstream:
                upstream.close()

    listener = socket.socket()
    listener.setsockopt(socket.SOL_SOCKET, socket.SO_EXCLUSIVEADDRUSE, 1)
    listener.bind((address, int(port)))
    server = await asyncio.start_server(handle, sock=listener)
    async with server:
        await server.serve_forever()


if __name__ == "__main__":
    asyncio.run(main(*sys.argv[1:]))
