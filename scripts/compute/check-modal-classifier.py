"""Replay redacted Scheme B stage records with real 1.7.1 protobuf messages, offline."""
import asyncio
import hashlib
import json
from pathlib import Path
import runpy
import sys
import unittest

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import modal_zero as zero
from modal_zero import pb

Fixture = runpy.run_path(str(HERE / "check-modal-round.py"))["Fixture"]
classify = runpy.run_path(str(HERE / "probe-m92.py"))["classify"]
CREATE = "Creating GPU memory snapshot for Function."
RESTORE = "Restoring Function from memory snapshot."
B0 = dict(archive_verified=31346, archive_unpacked=29646, activated=85243, engine_ready=20145,
          warmup_graph=12857, warmup=12867, engine_start=33761, capture_ready=119236,
          revalidated=3, engine_probe=15, engine_retained=55, generation=3420)
B1 = dict(revalidated=36, engine_probe=302, engine_retained=346, generation=5060)
IDENTITY = dict(run="offline", deployment="cdp_" + "a"*24, revision=1, artifact="build-" + "b"*64)
BIND = dict(IDENTITY, app="isolated", functions=dict(worker="worker", web="web"), mode="gpu")
PNG = hashlib.sha256(b"redacted").hexdigest()
SAMPLE = dict(IDENTITY, success=True, zero="operator_verified", zero_at=190, issued_at=200,
              target="modal", trial=True, trial_ms=27547, width=512, height=512,
              handle="taskworker", request="redacted-id", png_sha256=PNG)


class Replay(Fixture):
    def __init__(self, stages, messages, behavior, descriptor, previous):
        self.d, self.stages, self.messages = BIND, stages, messages
        self.descriptor, self.behavior = descriptor, behavior
        self.calls = [("job", 100)] + ([("task", 200)] if previous else [])

    async def TaskGetInfo(self, req):
        reply = await super().TaskGetInfo(req)
        reply.info.snapshot_behavior = pb.TaskSnapshotBehavior.Value("TASK_SNAPSHOT_BEHAVIOR_" + self.behavior)
        return reply

    async def AppFetchLogs(self, req):
        reply = pb.AppFetchLogsResponse()
        foreign = reply.batches.add(task_id="other")
        for msg in (CREATE, RESTORE):
            foreign.items.add(data=msg, file_descriptor=pb.FILE_DESCRIPTOR_INFO)
        batch = reply.batches.add(task_id=req.task_id)
        for message in self.messages:
            batch.items.add(data=message+"\n", file_descriptor=self.descriptor)
        for stage, ms in self.stages.items():
            if stage == "legacy_activation":
                batch.items.add(data=json.dumps(dict(stage="activated")), file_descriptor=pb.FILE_DESCRIPTOR_STDOUT)
                continue
            row = dict(stage=stage, elapsed_ms=ms, artifact=BIND["artifact"], mode="gpu", container=req.task_id)
            if stage == "activated":
                row.update(layout="archive", verification_ms=24227, runtime_ms=61014, weight_bytes=6938081905)
            if stage == "revalidated":
                row["verify"] = "stat"
            if stage in ("generation", "warmup_graph"):
                row.update(checkpoint_cached=stage == "generation", sampled=True, decoded=True)
            if stage == "generation":
                row.update(png_sha256=PNG, request_hash=hashlib.sha256(SAMPLE["request"].encode()).hexdigest())
            batch.items.add(data=json.dumps(row), file_descriptor=pb.FILE_DESCRIPTOR_STDOUT)
        return reply


def replay(stages=B1, messages=(RESTORE,), behavior="UNSPECIFIED", previous=True, descriptor=pb.FILE_DESCRIPTOR_INFO):
    stub = Replay(stages, messages, behavior, descriptor, previous)

    def view(calls):
        data = dict(begin=190, app=BIND["app"])
        for role in BIND["functions"]:
            data[role] = dict(calls={k+role: k+role for k, _ in calls},
                              terminated={k+role: at+2 for k, at in calls})
        return data

    prior = view(stub.calls[:1]) if previous else None
    owner, issued = stub.calls[-1]
    evidence = asyncio.run(zero.attribution(stub, BIND, view(stub.calls), prior, owner+"worker", issued))
    return dict(IDENTITY, **evidence)


class Checks(unittest.TestCase):
    def test_scheme_b(self):
        capture = replay(B0, [CREATE], previous=False)
        self.assertEqual((capture["event"], capture["platform_snapshot"], capture["stages"]),
                         ("created", "SNAPSHOT", B0))
        self.assertEqual(replay(B0, [CREATE])["event"], "rebuilt")
        result = replay(messages=[RESTORE, "Runner terminated."])
        self.assertEqual((result["snapshot"], result["platform_snapshot"], result["event"], result["stages"]),
                         ("UNSPECIFIED", "RESTORE", "restored", B1))
        self.assertEqual(classify(SAMPLE, result), "direct_restore")
        self.assertEqual(classify(dict(SAMPLE, trial=False, delivered_ms=27547), result), "direct_restore")

    def test_missing_foreign_spoofed_or_conflicting_logs(self):
        for kw in (dict(messages=[]), dict(messages=[RESTORE+" extra"]), dict(messages=[CREATE, RESTORE]),
                   dict(descriptor=pb.FILE_DESCRIPTOR_STDOUT), dict(descriptor=pb.FILE_DESCRIPTOR_STDERR),
                   dict(behavior="SNAPSHOT"), dict(behavior="NONE"), dict(behavior="RESTORE", messages=[CREATE]),
                   dict(behavior="RESTORE", messages=[CREATE, RESTORE]), dict(stages=B0), dict(stages={})):
            with self.subTest(kw=kw):
                result = replay(**kw)
                self.assertEqual(result["event"], "unknown")
                self.assertEqual(classify(SAMPLE, result | dict(event="restored")), "unknown")
        for messages in ([], [RESTORE], [CREATE, RESTORE]):
            self.assertEqual(replay(B0, messages, previous=False)["event"], "unknown")
        self.assertEqual(replay(B1, [CREATE], previous=False)["event"], "unknown")
        self.assertEqual(replay(B0, [RESTORE], "SNAPSHOT", False)["event"], "unknown")

    def test_explicit_and_trace_requirements(self):
        self.assertEqual(classify(SAMPLE, replay(messages=[], behavior="RESTORE")), "direct_restore")
        self.assertEqual(replay(B0, [], "SNAPSHOT", False)["event"], "created")
        self.assertEqual(replay(B1 | dict(activated=1))["event"], "unknown")
        self.assertEqual(replay(B1 | dict(legacy_activation=1))["event"], "unknown")
        self.assertEqual(replay(B1 | dict(capture_ready=1))["event"], "unknown")
        result = replay()
        for k in ("handle", "trace_container", "request_hash", "png_sha256", "new_container",
                  "checkpoint_cached", "sampled", "decoded", "platform_snapshot"):
            self.assertNotEqual(classify(SAMPLE, result | {k: None}), "direct_restore")


if __name__ == "__main__":
    unittest.main()
