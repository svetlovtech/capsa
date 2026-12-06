"""Bridge capsa's generic rerank request to a local TEI /rerank endpoint."""

import argparse
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
from urllib.request import Request, urlopen


class Handler(BaseHTTPRequestHandler):
    def do_POST(self):
        if self.path != "/rerank":
            self.send_error(404)
            return
        try:
            length = int(self.headers["Content-Length"])
            if not 0 < length <= 8 << 20:
                raise ValueError
            request = json.loads(self.rfile.read(length))
            payload = {"query": request["query"], "texts": request["documents"]}
        except (KeyError, TypeError, ValueError):
            self.send_error(400)
            return
        try:
            upstream = Request(self.server.rerank, json.dumps(payload).encode(),
                               {"Content-Type": "application/json"})
            with urlopen(upstream, timeout=45) as response:
                ranks = json.load(response)
            body = json.dumps({"results": [{"index": r["index"], "relevance_score": r["score"]}
                                           for r in ranks]}).encode()
        except (OSError, KeyError, TypeError, ValueError):
            self.send_error(502)
            return
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def log_message(self, *_args):
        pass


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--port", type=int, required=True)
    parser.add_argument("--tei-port", type=int, required=True)
    args = parser.parse_args()
    with ThreadingHTTPServer(("127.0.0.1", args.port), Handler) as server:
        server.rerank = f"http://127.0.0.1:{args.tei_port}/rerank"
        server.serve_forever()


if __name__ == "__main__":
    main()
