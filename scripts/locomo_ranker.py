#!/usr/bin/env python3
"""Loopback-only evaluation endpoint for the pinned TinyBERT cross-encoder."""
import argparse
from hashlib import sha256
from http.server import BaseHTTPRequestHandler, HTTPServer
import json
from pathlib import Path
import tempfile
from urllib.request import urlopen

import numpy as np
import onnxruntime as ort
from tokenizers import Tokenizer

MODEL = "Xenova/ms-marco-TinyBERT-L-2-v2"
REV = "b76bb5e1fefd66aa36cd108622d768e86c015ff1"
WEIGHTS = "026c2ec3257cd351696e45bbd6040bb83cf818ba89059b4344bd6350138b62ce"


class Handler(BaseHTTPRequestHandler):
    def do_GET(self):
        self.send_response(200 if self.path == "/health" else 404)
        self.end_headers()

    def do_POST(self):
        if self.path != "/rerank":
            self.send_error(404)
            return
        length = int(self.headers.get("Content-Length", "0"))
        if not 0 < length <= 8 << 20:
            self.send_error(413)
            return
        try:
            body = json.loads(self.rfile.read(length))
            if body["model"] != MODEL:
                raise ValueError("unexpected model")
            pairs = [(body["query"], doc) for doc in body["documents"]]
            encoded = self.server.tokenizer.encode_batch(pairs)
            values = {name: np.array([getattr(pair, field) for pair in encoded], dtype=np.int64)
                      for name, field in self.server.inputs.items()}
            logits = self.server.model.run(None, values)[0].reshape(len(pairs))
            scores = 1 / (1 + np.exp(-logits))
            result = json.dumps({"results": [{"index": i, "relevance_score": float(score)}
                                             for i, score in enumerate(scores)]}).encode()
        except (ValueError, TypeError, KeyError):
            self.send_error(400)
            return
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(result)))
        self.end_headers()
        self.wfile.write(result)

    def log_request(self, code="-", size="-"):
        if int(code) >= 400:
            super().log_request(code, size)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--cache", type=Path, required=True)
    parser.add_argument("--port", type=int, default=8799)
    args = parser.parse_args()
    args.cache.mkdir(parents=True, exist_ok=True)
    for name in ("tokenizer.json", "onnx/model_quantized.onnx"):
        dest = args.cache / Path(name).name
        if not dest.is_file():
            with urlopen(f"https://huggingface.co/{MODEL}/resolve/{REV}/{name}", timeout=120) as r:
                with tempfile.TemporaryDirectory(dir=args.cache) as tmp:
                    downloaded = Path(tmp) / dest.name
                    downloaded.write_bytes(r.read())
                    downloaded.replace(dest)
    weights = args.cache / "model_quantized.onnx"
    if sha256(weights.read_bytes()).hexdigest() != WEIGHTS:
        raise ValueError("cross-encoder checksum mismatch")
    tokenizer = Tokenizer.from_file(str(args.cache / "tokenizer.json"))
    tokenizer.enable_truncation(max_length=256)
    tokenizer.enable_padding()
    options = ort.SessionOptions()
    options.intra_op_num_threads = 2
    model = ort.InferenceSession(str(weights), options, providers=["CPUExecutionProvider"])
    fields = {"input_ids": "ids", "attention_mask": "attention_mask", "token_type_ids": "type_ids"}
    with HTTPServer(("127.0.0.1", args.port), Handler) as server:
        server.tokenizer = tokenizer
        server.model = model
        server.inputs = {inp.name: fields[inp.name] for inp in model.get_inputs()}
        server.serve_forever()
