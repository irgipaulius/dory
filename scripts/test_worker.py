#!/usr/bin/env python3
"""Unit tests for the worker protocol helpers. No CTranslate2 and no downloads."""

import importlib.util
import unittest
from pathlib import Path

_PATH = Path(__file__).with_name("worker.py")
_spec = importlib.util.spec_from_file_location("dory_worker", _PATH)
worker = importlib.util.module_from_spec(_spec)
_spec.loader.exec_module(worker)


class WorkerTest(unittest.TestCase):
    def test_append_eos_once(self):
        self.assertEqual(worker.append_eos(["▁Hallo", "▁Welt"]), ["▁Hallo", "▁Welt", "</s>"])
        self.assertEqual(worker.append_eos(["</s>"]), ["</s>"])
        self.assertEqual(worker.append_eos([]), ["</s>"])

    def test_max_decoding_length(self):
        self.assertEqual(worker.max_decoding_length(10), 23)
        self.assertEqual(worker.max_decoding_length(0), 9)

    def test_fake_model_appends_eos(self):
        model = worker.FakeModel()
        text = model.translate("Schöner Platz", "de", "en")
        self.assertEqual(text, "Platz Schöner")
        self.assertEqual(model.seen[0][-1], "</s>")

    def test_service_ping_and_translate(self):
        svc = worker.Service(Path("."), intra=1, inter=1, fake=True)
        self.assertEqual(svc.handle({"op": "ping"})["op"], "pong")
        resp = svc.handle({"op": "translate", "items": [{"text": "one two", "source": "de", "target": "en"}]})
        self.assertEqual(resp["items"][0]["text"], "two one")
        self.assertEqual(resp["items"][0]["model_version"], "fake@test")


if __name__ == "__main__":
    unittest.main()
