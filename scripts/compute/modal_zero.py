"""Read-only Modal 1.7.1 evidence for one isolated RelayMux deployment."""
import asyncio
import hashlib
import json
import re
import time

from modal_proto import api_pb2 as pb


def require(ok, code):
    if not ok:
        raise ValueError(code)


def peaks(response):
    """Keep provider nulls distinct from observed zero. Roll up all variants per function."""
    require(response.bucket_secs == 60, "wrong_bucket_width")
    series = {}
    for s in response.series:
        if s.name not in ("total_containers_max", "live_containers_max"):
            continue
        require(s.name not in series, "duplicate_series")
        by_time = series[s.name] = {}
        for p in s.points:
            stamp = p.timestamp.seconds
            require(stamp > 0 and stamp % 60 == 0 and not p.timestamp.nanos and stamp not in by_time, "metric_time")
            by_time[stamp] = p.value if p.HasField("value") else None
    total = series.get("total_containers_max", {})
    live = series.get("live_containers_max", {})
    require(total and total.keys() == live.keys(), "metric_times")
    # A missing counterpart must not hide a positive queue or running count.
    for ts in total:
        if total[ts] is None or live[ts] is None:
            require(total[ts] in (0, None) and live[ts] in (0, None), "metric_conflict")
    complete = {ts: (total[ts], live[ts]) for ts in total if total[ts] is not None and live[ts] is not None}
    require(complete, "metric_missing")
    require(all(n >= running >= 0 for n, running in complete.values()), "metric_conflict")
    return len(total), complete


def quiet_minutes(values, after, before):
    """Minute timestamps are UTC interval starts. Never accept the open minute."""
    return {ts for ts, counts in values.items() if ts >= after and ts + 60 <= before and counts == (0, 0)}


def verify_pair(first, second, settled_at, now, *, window=180):
    """Validate two read-only observations. Does not issue a request or a zero record."""
    require(0 < settled_at <= first["begin"] <= first["end"] <= second["begin"] <= second["end"] <= now,
            "clock_order")
    require(window in (180, 300) and second["begin"] - first["end"] >= 5
            and now - settled_at <= window and now - second["begin"] <= 60,
            "observation_time")
    for key in ("app", "version", "deployment", "artifact", "revision", "functions"):
        require(first[key] and first[key] == second[key], "identity_drift")
    require(set(first["functions"]) == {"web", "worker"} and all(first["functions"].values())
            and len(set(first["functions"].values())) == 2, "roles")
    ended = settled_at
    for view in (first, second):
        require(view["deployed"] is True and view["task_count"] == 0 and view["settled"] is True, "not_idle")
        for role in ("web", "worker"):
            data = view[role]
            require(data["counts"] == (0, 0, 0), "function_busy")
            require(data["calls"] and data["calls"] == first[role]["calls"] and data["all_success"] is True,
                    "call_history")
            require(data["terminated"] and data["terminated"] == first[role]["terminated"]
                    and all(0 < t <= view["begin"] for t in data["terminated"].values()), "unfinished_container")
            require(set(data["calls"].values()) == set(data["terminated"]) and all(data["calls"])
                    and all(data["terminated"]), "missing_container")
            ended = max(ended, *data["terminated"].values())
    require(set(first["web"]["terminated"]).isdisjoint(first["worker"]["terminated"]), "mixed_roles")
    # Both roles must have explicit zeros for the same most recent complete interval.
    latest = int(second["begin"] // 60) * 60 - 60
    for role in ("web", "worker"):
        values = second[role]["peaks"]
        require(latest in quiet_minutes(values, ended, second["begin"]), "no_common_minute")
        require(all(counts == (0, 0) for ts, counts in values.items() if ts >= latest), "new_container")
    return latest


def verify_new_task(before, issued_at, app, task, call, is_gpu):
    """A preexisting, unidentified or prematurely enqueued task invalidates this sample."""
    if before is not None:
        require(0 <= issued_at - before["begin"] <= 60 and app == before["app"], "stale_or_wrong_app")
        require(call.function_call_id not in before["worker" if is_gpu else "web"]["calls"], "call_reuse")
    prior = set(before["web"]["terminated"]) | set(before["worker"]["terminated"]) if before else set()
    require(task.id and task.id == call.container_id and task.id not in prior, "container_reuse")
    require(call.function_call_id
            and call.status == pb.FUNCTION_CALL_INPUT_STATUS_SUCCESS, "call_status")
    require(issued_at <= task.enqueued_at <= task.started_at <= task.finished_at
            and issued_at <= call.enqueued_at.ToNanoseconds() / 1e9 <= task.finished_at, "premature_start")
    if is_gpu:
        require(is_l4(task) and task.gpu_config.count <= 1, "wrong_gpu")
    else:
        # A zero count alone is also the protobuf default for missing hardware evidence.
        labels = {task.gpu_type, task.gpu_config.gpu_type} - {""}
        require(labels == {"CPU"} and task.gpu_config.count == 0
                and task.gpu_config.type == pb.GPU_TYPE_UNSPECIFIED, "unexpected_gpu")


def is_l4(task):
    gpu = (task.gpu_type, task.gpu_config.gpu_type, pb.GPUType.Name(task.gpu_config.type))
    return any(re.search(r"(^|[^A-Za-z0-9])L4($|[^A-Za-z0-9])", item) for item in gpu)


async def calls_for(stub, fid):
    req = pb.FunctionCallFetchRequest(function_id=fid, all_variants=True, tail=pb.FunctionCallFetchRequest.Tail(count=100))
    calls = (await stub.FunctionCallFetch(req)).function_call_inputs
    require(len(calls) < 100, "truncated_calls")
    require(calls and all(c.container_id and c.function_call_id for c in calls), "calls_incomplete")
    return calls


async def current_view(stub, binding, settled_at, on_metric=None, *, window=180):
    """Read one pinned deployment after settlement. Keep missing metrics distinct from zeros."""
    require(binding["settled"] is True and settled_at > 0, "settlement_required")
    require(re.fullmatch(r"cdp_[A-Za-z0-9_-]{24}", binding["deployment"])
            and re.fullmatch(r"build-[0-9a-f]{64}", binding["artifact"]), "invalid_identity")
    name = "rm-" + hashlib.sha256(binding["deployment"].encode()).hexdigest()[:24]
    aid = binding["app"]
    view = {k: binding[k] for k in ("deployment", "artifact", "revision", "settled")}
    view["begin"] = time.time()
    require(window in (180, 300) and 0 <= view["begin"] - settled_at <= window, "observation_time")

    async def exact_app():
        info = (await stub.AppGetInfo(pb.AppGetInfoRequest(app_id=aid))).info
        require(info.app_id == aid and info.description == name and info.lifecycle.app_state == pb.APP_STATE_DEPLOYED
                and info.lifecycle.version == binding["version"] and not info.lifecycle.stopped_at, "identity_drift")
        require(set(info.functions.values()) == set(binding["functions"].values()), "function_drift")
        return info

    info = await exact_app()
    require(0 < info.lifecycle.created_at <= view["begin"], "app_creation_time")
    view.update(app=aid, deployed=True, version=info.lifecycle.version, functions=dict(binding["functions"]))

    async def function_view(fid):
        live = await stub.FunctionGetCurrentStats(pb.FunctionGetCurrentStatsRequest(function_id=fid))
        calls = await calls_for(stub, fid)
        mapping = {c.function_call_id: c.container_id for c in calls}
        require(len(mapping) == len(calls), "replayed_call")
        finished = {}
        for tid in set(mapping.values()):
            task = await stub.TaskGetInfo(pb.TaskGetInfoRequest(task_id=tid))
            require(task.app_id == aid and task.info.id == tid, "task_mismatch")
            finished[tid] = task.info.finished_at
        req = pb.FunctionGetMetricsRequest(function_id=fid, bucket_secs=60, groups=["containers"], rollup=True)
        # On this deployment an idle-only query returned nulls for explicit zero minutes.
        # Include the app's history, but verify_pair still checks the latest full minute only.
        req.since.FromSeconds(int(info.lifecycle.created_at // 60) * 60)
        req.until.FromSeconds(int(view["begin"]))
        reply = await stub.FunctionGetMetrics(req)
        if on_metric:
            on_metric("web" if fid == roles["web"] else "worker", req, reply)
        _, values = peaks(reply)
        return dict(counts=(live.num_total_tasks, live.backlog, live.num_running_inputs), calls=mapping,
                    all_success=all(c.status == pb.FUNCTION_CALL_INPUT_STATUS_SUCCESS for c in calls),
                    terminated=finished, peaks=values)

    roles = view["functions"]
    require(set(roles) == {"web", "worker"} and roles["web"] != roles["worker"]
            and info.functions.get("web") == roles["web"] and len(info.functions) == 2, "roles")
    # Modal limits FunctionGetMetrics to one request per second per workspace.
    view["web"] = await function_view(roles["web"])
    await asyncio.sleep(1.1)
    view["worker"] = await function_view(roles["worker"])
    tasks = await stub.TaskList(pb.TaskListRequest(app_id=aid, environment_name=info.environment_name))
    view["task_count"] = len(tasks.tasks)
    await exact_app()
    view["end"] = time.time()
    return view

async def attribution(stub, binding, view, previous, handle, issued):
    """Bind this exact execution to the only new Worker and web call after the observed zero."""
    worker = None
    for role in ("worker", "web"):
        prior = previous[role]["calls"] if previous else {}
        current = view[role]["calls"]
        require(prior.items() <= current.items() and len(current) == len(prior) + 1, "extra_or_missing_call")
        new_id, = current.keys() - prior.keys()
        require(role != "worker" or new_id == handle, "handle_mismatch")
        calls = await calls_for(stub, binding["functions"][role])
        require(len(calls) == len(current) and {c.function_call_id: c.container_id for c in calls} == current,
                "call_drift")
        call = next(c for c in calls if c.function_call_id == new_id)
        task = await stub.TaskGetInfo(pb.TaskGetInfoRequest(task_id=call.container_id))
        require(task.app_id == binding["app"] and task.info.id == call.container_id
                and task.info.finished_at == view[role]["terminated"][call.container_id], "task_drift")
        verify_new_task(previous, issued, task.app_id, task.info, call, role == "worker")
        if role == "worker":
            worker = task.info

    req = pb.AppFetchLogsRequest(app_id=binding["app"], task_id=worker.id, limit=1000)
    req.since.FromSeconds(int(issued) - 5)
    req.until.FromSeconds(int(time.time()) + 1)
    logs = await stub.AppFetchLogs(req)
    require(sum(len(batch.items) for batch in logs.batches) < req.limit, "possibly_truncated_logs")
    stages = {}
    details = {}
    messages = {"Creating GPU memory snapshot for Function.": "SNAPSHOT",
                "Restoring Function from memory snapshot.": "RESTORE"}
    markers = set()
    legacy_activation = False
    facts = ("checkpoint_cached", "sampled", "decoded")
    for batch in logs.batches:
        if batch.task_id != worker.id:
            continue
        for item in batch.items:
            for line in item.data.splitlines():
                if item.file_descriptor == pb.FILE_DESCRIPTOR_INFO:
                    if line.strip() in messages:
                        markers.add(messages[line.strip()])
                    continue
                try:
                    data = json.loads(line)
                except ValueError:
                    continue
                if not isinstance(data, dict) or data.get("stage") not in (
                    "activation", "capture_ready", "engine_start", "engine_retained", "engine_restart", "revalidated",
                    "archive_verified", "archive_unpacked", "activated", "engine_ready", "engine_probe",
                    "warmup_graph", "warmup", "generation", "probe_timeout"
                ):
                    continue
                if data["stage"] == "activated" and not {"mode", "artifact", "container"} & data.keys():
                    # Former workers printed aggregate activation timings without a task binding.
                    legacy_activation = True
                    continue
                require(data.get("mode") == binding["mode"] and data.get("artifact") == binding["artifact"]
                        and data.get("container") == worker.id, "trace_identity")
                stage = data["stage"]
                if stage in ("engine_ready", "warmup_graph", "warmup") and stage in stages and "capture_ready" in stages:
                    stage = "post_" + stage
                require(stage not in stages and type(data["elapsed_ms"]) is int
                        and data["elapsed_ms"] >= 0, "trace_conflict")
                stages[stage] = data["elapsed_ms"]
                if stage == "activated":
                    require(data.get("layout") in ("archive", "image"), "runtime_layout")
                    details["layout"] = data["layout"]
                    for key in ("verification_ms", "runtime_ms", "weight_bytes"):
                        require(type(data.get(key)) is int and data[key] >= 0, "activation_stats")
                        details[key] = data[key]
                if stage == "generation" or stage.endswith("warmup_graph"):
                    evidence = {k: data[k] if type(data.get(k)) is bool else "unknown" for k in facts}
                    if stage == "generation":
                        details.update(evidence)
                        for key in ("request_hash", "png_sha256", "output_hash"):
                            if re.fullmatch("[0-9a-f]{64}", data.get(key) or ""):
                                details[key] = data[key]
                    else:
                        details[stage] = evidence
    snapshot = pb.TaskSnapshotBehavior.Name(worker.snapshot_behavior).removeprefix("TASK_SNAPSHOT_BEHAVIOR_")
    platform_snapshot = "CONFLICT" if len(markers) > 1 else next(iter(markers), None)
    behavior = platform_snapshot if snapshot == "UNSPECIFIED" else snapshot
    if platform_snapshot and behavior != platform_snapshot:
        behavior = None
    engines = {"engine_retained", "engine_restart"} & stages.keys()
    require(len(engines) <= 1, "engine_conflict")
    if any(s.startswith("post_") for s in stages):
        require("engine_restart" in engines, "unexpected_rewarm")
    event = "unknown"
    if behavior == "SNAPSHOT" and "capture_ready" in stages:
        event = "rebuilt" if previous else "created"
    elif (behavior == "RESTORE" and "revalidated" in stages and not legacy_activation
          and not {"activated", "activation", "capture_ready"} & stages.keys()):
        event = "restored"
    elif behavior == "NONE" and not {"capture_ready", "revalidated"} & stages.keys():
        event = "full_cold"
    require(binding["mode"] != "off" or (snapshot in ("NONE", "UNSPECIFIED")
            and not markers and not ({"capture_ready", "revalidated"} & stages.keys())), "unexpected_snapshot")
    return dict(mode=binding["mode"], snapshot=snapshot, platform_snapshot=platform_snapshot,
                event=event, stages=stages, **details,
                new_container=previous is not None,
                engine=next(iter(engines), "unknown"), gpu="L4", container=worker.id,
                trace_container=worker.id if stages else None, handle=handle, queued=worker.enqueued_at,
                started=worker.started_at, finished=worker.finished_at)
