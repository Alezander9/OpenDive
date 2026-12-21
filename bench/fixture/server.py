#!/usr/bin/env python3
"""Fixture server: serves fixture.html, hands the page its current task, logs every page event.
All times are time.time() of this Mac, the same clock as the page (Date)."""
import json, os, sys, time, threading
from http.server import ThreadingHTTPServer, BaseHTTPRequestHandler

HERE = os.path.dirname(os.path.abspath(__file__))
DATA = os.path.expanduser(sys.argv[1] if len(sys.argv) > 1 else 'data')
os.makedirs(DATA, exist_ok=True)
LOG = open(os.path.join(DATA, 'events.jsonl'), 'a', buffering=1)
lock = threading.Lock()
state = {'seq': 0, 'task': 'idle', 'params': {}}
events = []


def log(ev):
    with lock:
        ev['t_srv'] = time.time()
        events.append(ev)
        LOG.write(json.dumps(ev) + '\n')


class H(BaseHTTPRequestHandler):
    def log_message(self, *a):
        pass

    def send(self, code, body, ctype='application/json'):
        b = body if isinstance(body, bytes) else json.dumps(body).encode()
        self.send_response(code)
        self.send_header('Content-Type', ctype)
        self.send_header('Cache-Control', 'no-store')
        self.send_header('Content-Length', str(len(b)))
        self.end_headers()
        self.wfile.write(b)

    def body(self):
        n = int(self.headers.get('Content-Length') or 0)
        return json.loads(self.rfile.read(n) or b'{}')

    def do_GET(self):
        if self.path == '/':
            return self.send(200, open(os.path.join(HERE, 'fixture.html'), 'rb').read(), 'text/html')
        if self.path == '/cmd':
            return self.send(200, state)
        if self.path.startswith('/events'):
            since = int(self.path.split('since=')[1]) if 'since=' in self.path else 0
            with lock:
                return self.send(200, [e for e in events if e.get('seq', 0) >= since])
        self.send(404, {})

    def do_POST(self):
        b = self.body()
        if self.path == '/log':
            log(b)
            return self.send(200, {})
        if self.path == '/task':  # from the runner: {task, params, run}
            with lock:
                state['seq'] += 1
                state['task'] = b['task']
                state['params'] = b.get('params', {})
                state['run'] = b.get('run', '')
                seq = state['seq']
            log({'type': 'task_set', 'seq': seq, 'task': b['task'], 'params': state['params'], 'run': state['run']})
            return self.send(200, {'seq': seq})
        self.send(404, {})


ThreadingHTTPServer(('127.0.0.1', 8765), H).serve_forever()
