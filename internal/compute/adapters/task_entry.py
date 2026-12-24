"""Run one trusted request from the socket directory mounted for this container."""
import asyncio
import json
import os
from urllib.parse import urlsplit

from relaymux_modal_runner import handle
from task_socket import forward, receive, send


async def main():
    reader, writer = await asyncio.open_unix_connection("/run/job/request.sock")
    req = await receive(reader)
    proxy = None
    if req["egress_mode"] == "proxy_required":
        async def accept(r, w):
            await forward(r, w, lambda: asyncio.open_unix_connection("/run/job/proxy.sock"))
        proxy = await asyncio.start_server(accept, "127.0.0.1", 0)
        endpoint = urlsplit(req["proxy_url"])
        auth = endpoint.netloc.rpartition("@")[0]
        auth = auth + "@" if auth else ""
        req["proxy_url"] = f"{endpoint.scheme}://{auth}127.0.0.1:{proxy.sockets[0].getsockname()[1]}"
    async def watch_launcher():
        # PID 1 owns this disposable container. Exiting stops the CLI and its children
        # even if the launcher was killed before its normal cleanup could run.
        await reader.read(1)
        os._exit(2)

    monitor = asyncio.create_task(watch_launcher())
    try:
        result, _ = await asyncio.to_thread(handle, json.dumps(req))
        await send(writer, result)
    finally:
        monitor.cancel()
        if proxy:
            proxy.close()
        writer.close()
        await writer.wait_closed()


if __name__ == "__main__":
    asyncio.run(main())
