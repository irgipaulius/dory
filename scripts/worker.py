#!/usr/bin/env python3
"""Dory translation worker.

Speaks one JSON object per connection on a Unix socket. The Go client sends
plain text. This process is the only place that tokenizes.

Marian Opus-MT stops the decoder only when the source token list ends with
the EOS token ``</s>``. ``append_eos`` always adds that token after the
SentencePiece pieces. ``max_decoding_length`` caps the decode at about
1.5 times the source piece count, plus 8.
"""

from __future__ import annotations

import argparse
import json
import os
import socket
import sys
from pathlib import Path


def append_eos(pieces):
    """Return SentencePiece pieces with a trailing Marian ``</s>`` token."""
    out = list(pieces)
    if not out or out[-1] != "</s>":
        out.append("</s>")
    return out


def max_decoding_length(n_source_tokens: int) -> int:
    """Cap the decoder at ~1.5x the source piece count, plus 8."""
    n = int(n_source_tokens)
    if n < 1:
        n = 1
    return int(n * 1.5) + 8


class FakeModel:
    """Deterministic stand-in used by unit tests. Not used in production."""

    def __init__(self):
        self.version = "fake@test"
        self.seen = []

    def translate(self, text: str, source: str, target: str) -> str:
        pieces = append_eos(text.split())
        self.seen.append(pieces)
        _ = max_decoding_length(len(text.split()))
        return " ".join(reversed(text.split()))


class CT2Model:
    def __init__(self, directory: Path, intra: int, inter: int):
        import ctranslate2
        import sentencepiece as spm

        self.version = (directory / "VERSION").read_text(encoding="utf-8").strip()
        self.translator = ctranslate2.Translator(
            str(directory),
            device="cpu",
            inter_threads=inter,
            intra_threads=intra,
            compute_type="int8",
        )
        src = directory / "source.spm"
        tgt = directory / "target.spm"
        if not tgt.exists():
            tgt = src
        self.src = spm.SentencePieceProcessor(model_file=str(src))
        self.tgt = spm.SentencePieceProcessor(model_file=str(tgt))

    def translate(self, text: str, source: str, target: str) -> str:
        pieces = self.src.encode(text, out_type=str)
        # Source length for the cap is the SentencePiece piece count, before EOS.
        cap = max_decoding_length(len(pieces))
        # Always append Marian source EOS or the decoder will not stop.
        tokens = append_eos(pieces)
        results = self.translator.translate_batch(
            [tokens],
            beam_size=2,
            max_decoding_length=cap,
        )
        hyp = results[0].hypotheses[0]
        hyp = [tok for tok in hyp if tok not in ("</s>", "<unk>")]
        return self.tgt.decode(hyp).strip()


class Service:
    def __init__(self, models_dir: Path, intra: int, inter: int, fake: bool):
        self.models = {}
        self.fake = fake
        if fake:
            return
        if not models_dir.is_dir():
            return
        for child in sorted(models_dir.iterdir()):
            if not (child / "model.bin").is_file():
                continue
            key = child.name
            try:
                self.models[key] = CT2Model(child, intra, inter)
            except Exception as exc:  # noqa: BLE001 - keep the worker up for other pairs
                print(f"worker: skip {key}: {exc}", file=sys.stderr)

    def handle(self, msg: dict) -> dict:
        op = msg.get("op") or "translate"
        if op == "ping":
            return {"op": "pong", "models": sorted(self.models)}
        items = msg.get("items") or []
        out = []
        for item in items:
            text = item.get("text") or ""
            source = item.get("source") or ""
            target = item.get("target") or ""
            if self.fake:
                model = FakeModel()
                out.append({"text": model.translate(text, source, target), "model_version": model.version})
                continue
            key = f"{source}-{target}"
            model = self.models.get(key)
            if model is None:
                raise RuntimeError(f"model {key} is not loaded")
            out.append({"text": model.translate(text, source, target), "model_version": model.version})
        return {"op": "translate", "items": out}


def serve(sock_path: str, service: Service) -> None:
    path = Path(sock_path)
    if path.exists():
        path.unlink()
    path.parent.mkdir(parents=True, exist_ok=True)
    srv = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
    srv.bind(str(path))
    os.chmod(path, 0o600)
    srv.listen(16)
    while True:
        conn, _ = srv.accept()
        with conn:
            buf = b""
            while b"\n" not in buf:
                chunk = conn.recv(65536)
                if not chunk:
                    break
                buf += chunk
            if not buf:
                continue
            line = buf.split(b"\n", 1)[0]
            try:
                msg = json.loads(line.decode("utf-8"))
                resp = service.handle(msg)
            except Exception as exc:  # noqa: BLE001 - return the error to the API
                resp = {"error": str(exc)}
            conn.sendall(json.dumps(resp).encode("utf-8") + b"\n")


def main(argv: list[str]) -> int:
    parser = argparse.ArgumentParser(description="Dory CTranslate2 worker")
    parser.add_argument("--socket", required=True)
    parser.add_argument("--models", default="")
    parser.add_argument("--intra", type=int, default=1)
    parser.add_argument("--inter", type=int, default=1)
    parser.add_argument("--fake", action="store_true")
    args = parser.parse_args(argv)
    intra = max(1, args.intra)
    inter = max(1, args.inter)
    service = Service(Path(args.models) if args.models else Path("."), intra, inter, args.fake)
    serve(args.socket, service)
    return 0


if __name__ == "__main__":
    raise SystemExit(main(sys.argv[1:]))
