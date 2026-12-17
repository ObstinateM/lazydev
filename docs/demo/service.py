"""A stand-in for a real service, for the recording of docs/demo.gif.

It listens on $PORT, prints the addresses of the other services that LazyDev
gave it, then a request from time to time.
"""

import http.server
import os
import random
import threading
import time


class Handler(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        self.send_response(200)
        self.end_headers()

    def log_message(self, *args):
        pass


name, port = os.environ["NAME"], int(os.environ["PORT"])
server = http.server.ThreadingHTTPServer(("127.0.0.1", port), Handler)
threading.Thread(target=server.serve_forever, daemon=True).start()

print(f"{name} listens on http://localhost:{port}")
for key in sorted(os.environ):
    if key.endswith("_URL") and key != "DATABASE_URL":  # it has a password
        print(f"  {key}={os.environ[key]}")

billing = os.environ.get("BILLING_URL", "")
prefix = "LOC" if "localhost" in billing else "INT"
routes = os.environ.get("ROUTES", "GET /health").split(",")
number = 1040
while True:
    time.sleep(random.uniform(0.7, 1.8))
    route = random.choice(routes)
    if route.startswith("POST /orders"):
        number += 1
        print(f"{route} 201 in {random.randint(8, 40)} ms, invoice {prefix}-{number} from billing")
    else:
        print(f"{route} 200 in {random.randint(2, 30)} ms")
