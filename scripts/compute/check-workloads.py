"""CPU contract and architecture checks. No platform SDK, network or credentials."""
import ast
from hashlib import sha256
import json
from pathlib import Path
import sys
import unittest


ROOT = Path(__file__).resolve().parents[2] / "internal" / "compute"
sys.path.insert(0, str(ROOT / "workloads"))
from contract import WorkerAdapter


def check_imports(source):
    for node in ast.walk(ast.parse(source)):
        if isinstance(node, ast.Import):
            names = [item.name for item in node.names]
        elif isinstance(node, ast.ImportFrom):
            names = [node.module or "", *(item.name for item in node.names)]
        elif isinstance(node, ast.Call):
            if getattr(node.func, "id", "") in {"__import__", "exec", "eval", "import_module"} or (
                getattr(node.func, "attr", "") == "import_module"
            ):
                raise ValueError("dynamic code loading")
            continue
        else:
            continue
        for module in names:
            if set(module.lower().split(".")) & {"modal", "runpod", "boto3", "kubernetes", "adapters"}:
                raise ValueError(f"platform import {module}")


def check_single_gpu_stage(source):
    """GPU runners cannot import or invoke cross-service orchestration."""
    forbidden_calls = {"run_pipeline", "execute_pipeline", "LogicalServices", "from_name", "spawn", "remote"}
    for node in ast.walk(ast.parse(source)):
        if isinstance(node, ast.Import):
            if any(item.name in {"runners.pipeline", "runners.sheetsage2"} for item in node.names):
                raise ValueError("GPU runner imports a CPU orchestration service")
        if isinstance(node, ast.ImportFrom):
            if (node.level and node.module in {"pipeline", "sheetsage2"}
                    or node.module in {"runners.pipeline", "runners.sheetsage2"}
                    or node.module in (None, "runners") and any(item.name in {"pipeline", "sheetsage2"} for item in node.names)):
                raise ValueError("GPU runner imports a CPU orchestration service")
        if isinstance(node, ast.Call):
            target = getattr(node.func, "id", getattr(node.func, "attr", ""))
            if target in forbidden_calls:
                raise ValueError("GPU runner invokes a nested stage")


class Fixture:
    """Small linear model and in-memory adapter doubles for the contract test."""
    def __init__(self):
        self.outputs, self.claims, self.states = {}, {}, {}
        self.calls = 0

    def read(self, name):
        return {"linear": b"[3, 5]"}[name]

    def write(self, key, data):
        self.outputs[key] = data
        return key

    def claim(self, key, digest):
        if key in self.claims:
            if self.claims[key] != digest:
                raise ValueError("idempotency conflict")
            return False
        self.claims[key] = digest
        self.states[key] = ("running", "")
        return True

    def finish(self, key, status, reference):
        self.states[key] = status, reference

    def observe(self, key):
        return self.states[key]

    def load(self, weights):
        self.slope, self.intercept = json.loads(weights["linear"])

    def infer(self, inputs):
        self.calls += 1
        yield str(self.slope * inputs["x"] + self.intercept).encode()
        yield b"\n"


class Contracts(unittest.TestCase):
    def test_boundaries(self):
        for sample in ("import os, modal as m", "from runpod.serverless import start",
                       "def f(): import modal", "__import__('runpod')"):
            with self.assertRaises(ValueError):
                check_imports(sample)
        for path in ROOT.rglob("*.py"):
            parts = path.relative_to(ROOT).parts
            if parts[:2] == ("artifacts", "modal") or parts[0] == "adapters":
                continue
            with self.subTest(path=path):
                source = path.read_text(encoding="utf-8")
                check_imports(source)
                if parts[0] == "runners" and path.stem not in {"pipeline", "sheetsage2"}:
                    check_single_gpu_stage(source)

    def test_inference(self):
        f = Fixture()
        with self.assertRaises(ValueError):
            WorkerAdapter(f, f, f, {"linear": "invalid"}, {})
        manifest = {"linear": sha256(f.read("linear")).hexdigest()}
        for _ in range(2):
            worker = WorkerAdapter(f, f, f, manifest, {"x": int})
            self.assertEqual(worker.submit("r", {"x": 7}), ("completed", "r"))
            self.assertEqual(f.outputs["r"], b"26\n")
        self.assertEqual(f.calls, 1)
        self.assertEqual(list(worker.stream({"x": 7})), [b"26", b"\n"])
        with self.assertRaises(ValueError):
            worker.submit("r", {"x": 8})
        with self.assertRaises(ValueError):
            worker.submit("bad", {"x": 7, "command": "denied"})
        self.assertEqual(f.observe("bad"), ("failed", "inference_failed"))


if __name__ == "__main__":
    unittest.main(verbosity=2)
