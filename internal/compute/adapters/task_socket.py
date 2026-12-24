"""Length-bounded task frames and half-close-aware forwarding for private job sockets."""
import asyncio
import json
import struct

MAX_FRAME = 2 << 20


async def receive(reader):
    size, = struct.unpack("!I", await reader.readexactly(4))
    if not 0 < size <= MAX_FRAME:
        raise ValueError("invalid task frame size")
    value = json.loads(await reader.readexactly(size))
    if not isinstance(value, dict):
        raise ValueError("invalid task frame")
    return value


async def send(writer, value):
    body = json.dumps(value, separators=(",", ":")).encode()
    if len(body) > MAX_FRAME:
        raise ValueError("task frame exceeds size limit")
    writer.write(struct.pack("!I", len(body)) + body)
    await writer.drain()


async def forward(reader, writer, connect):
    async def copy(source, target):
        while data := await source.read(65536):
            target.write(data)
            await target.drain()
        target.write_eof()

    peer = None
    try:
        incoming, peer = await asyncio.wait_for(connect(), 8)
        async with asyncio.TaskGroup() as tasks:
            tasks.create_task(copy(reader, peer))
            tasks.create_task(copy(incoming, writer))
    except (OSError, TimeoutError, ExceptionGroup):
        pass  # Closing both ends propagates tunnel failure to the client.
    finally:
        if peer:
            peer.close()
        writer.close()
