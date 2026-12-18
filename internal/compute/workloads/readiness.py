"""Platform health starts before mounting the model or importing the runtime."""
import http.server
import os
import threading
import time

ready = threading.Event()
started = time.monotonic()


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
    print("ready_ms", round((time.monotonic() - started) * 1000))
    ready.set()
