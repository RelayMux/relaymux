# CPU-only submission and polling keep long GPU calls outside the JavaScript hook timeout.
def install_image_tasks(api):
    import secrets
    from fastapi import HTTPException
    from fastapi.responses import JSONResponse

    async def enqueue(call, task=None):
        job_id = "img_" + secrets.token_hex(16)
        await image_calls.put.aio(job_id, (call.object_id, task))
        return JSONResponse(status_code=202, content={"id": job_id, "status": "queued"})

    async def lookup(job_id):
        entry = await image_calls.get.aio(job_id)
        if not entry:
            raise HTTPException(status_code=404, detail="Unknown image job")
        return modal.FunctionCall.from_id(entry[0]), entry[1]

    @api.get("/v1/image-jobs/{job_id}")
    async def poll(job_id: str):
        call, task = await lookup(job_id)
        try:
            result = await call.get.aio(timeout=0)
        except TimeoutError:
            return {"status": "in_progress"}
        except Exception as exc:
            print(f"Image job {job_id} failed ({type(exc).__name__})", flush=True)
            return {"status": "failed"}
        if task:
            result["task"] = task
        return {"status": "completed", "result": result}

    @api.post("/v1/image-jobs/{job_id}/cancel")
    async def cancel(job_id: str):
        call, _ = await lookup(job_id)
        await call.cancel.aio()
        return {"status": "cancelled"}

    return enqueue


image_calls = modal.Dict.from_name(f"{APP_NAME}-jobs", create_if_missing=True)
