"""Platform health starts before mounting the model or importing the runtime."""
import http.server
import json
import os
import secrets
import threading
import time

ready = threading.Event()
started = time.monotonic()
boot_id = secrets.token_hex(16)


def trace(stage, since, **fields):
    print(json.dumps(dict(stage=stage, boot_id=boot_id,
                          elapsed_ms=round((time.monotonic() - since) * 1000), **fields)), flush=True)


class Handler(http.server.BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def do_GET(self):
        self.send_response((200 if ready.is_set() else 204) if self.path == "/ping" else 404)
        self.send_header("Content-Length", "0")
        self.end_headers()


def start_health():
    if os.getenv("PORT_HEALTH") == "8001":
        server = http.server.ThreadingHTTPServer(("0.0.0.0", 8001), Handler)
        threading.Thread(target=server.serve_forever, daemon=True).start()


def mark_ready():
    ready.set()
    trace("ready_200", started)
