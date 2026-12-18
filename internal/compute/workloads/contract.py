"""Portable inference boundary. Only a trusted adapter supplies the runtime and I/O."""
from collections.abc import Iterable, Mapping
from hashlib import sha256
from typing import Protocol


class Runtime(Protocol):
    def load(self, weights: Mapping[str, bytes]) -> None: ...
    def infer(self, inputs: Mapping[str, object]) -> Iterable[bytes]: ...


class Storage(Protocol):
    def read(self, logical_name: str) -> bytes: ...
    def write(self, request_id: str, output: bytes) -> str: ...


class Jobs(Protocol):
    # Claim is a durable compare-and-set in the platform adapter. A pending
    # claim with a lost response is observed, never dispatched a second time.
    def claim(self, request_id: str, digest: str) -> bool: ...
    def finish(self, request_id: str, status: str, reference: str) -> None: ...
    def observe(self, request_id: str) -> tuple[str, str]: ...


class WorkerAdapter:
    def __init__(self, runtime: Runtime, storage: Storage, jobs: Jobs,
                 manifest: Mapping[str, str], fields: Mapping[str, type]):
        self.runtime, self.storage, self.jobs = runtime, storage, jobs
        self.fields = dict(fields)
        verified = {}
        for name, expected in manifest.items():
            data = storage.read(name)
            if sha256(data).hexdigest() != expected:
                raise ValueError("weight digest mismatch")
            verified[name] = data
        runtime.load(verified)

    def stream(self, inputs: Mapping[str, object]) -> Iterable[bytes]:
        if self.fields.keys() != inputs.keys() or any(
            type(inputs[k]) is not expected for k, expected in self.fields.items()
        ):
            raise ValueError("invalid published inputs")
        for chunk in self.runtime.infer(inputs):
            if not isinstance(chunk, bytes) or not chunk:
                raise ValueError("invalid model output")
            yield chunk

    def submit(self, request_id: str, inputs: Mapping[str, object]) -> tuple[str, str]:
        # The transport scopes request IDs to the immutable deployment revision.
        import json
        digest = sha256(json.dumps(inputs, sort_keys=True, allow_nan=False).encode()).hexdigest()
        if self.jobs.claim(request_id, digest):
            try:
                result = b"".join(self.stream(inputs))
                if not result:
                    raise ValueError("empty model output")
                ref = self.storage.write(request_id, result)
            except Exception:
                self.jobs.finish(request_id, "failed", "inference_failed")
                raise
            self.jobs.finish(request_id, "completed", ref)
        return self.jobs.observe(request_id)
