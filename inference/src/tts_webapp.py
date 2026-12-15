import os

import modal

JOBS_APP_NAME = "example-tts-jobs"

app = modal.App("example-tts-webapp")
image = (
    modal.Image.debian_slim(python_version="3.12")
    .uv_pip_install("fastapi[standard]")
    .env({
        "FRONTEND_ORIGINS": os.environ.get(
            "FRONTEND_ORIGINS",
            "http://localhost:5173,http://localhost:4173",
        )
    })
)


@app.function(image=image)
@modal.concurrent(max_inputs=100)
@modal.asgi_app()
def fastapi_app():
    from fastapi import FastAPI, File, Form, HTTPException, Response, UploadFile
    from fastapi.middleware.cors import CORSMiddleware
    from fastapi.responses import JSONResponse

    web_app = FastAPI()
    allowed_origins = [
        origin.strip()
        for origin in os.environ["FRONTEND_ORIGINS"].split(",")
        if origin.strip()
    ]
    web_app.add_middleware(
        CORSMiddleware,
        allow_origins=allowed_origins,
        allow_methods=["GET", "POST"],
        allow_headers=["*"],
        expose_headers=[
            "X-Inference-Seconds",
            "X-Audio-Duration-Seconds",
            "X-GPU-Model",
            "X-GPU-Peak-Memory-Allocated-Bytes",
            "X-GPU-Peak-Memory-Reserved-Bytes",
        ],
    )
    workers = {
        "audio8": "generate_audio8",
        "zonos3-mini": "generate_zonos3",
        "voxcpm2": "generate_voxcpm",
        "omnivoice": "generate_omnivoice",
        "voxtream3": "generate_voxtream",
    }

    @web_app.post("/generate")
    async def submit_generation(
        model: str = Form(...),
        text: str = Form(...),
        reference_text: str = Form(""),
        reference_audio: UploadFile = File(...),
    ):
        if model not in workers:
            raise HTTPException(
                status_code=422,
                detail=f"Unsupported model. Choose one of: {', '.join(workers)}",
            )
        if not text.strip():
            raise HTTPException(status_code=422, detail="text must not be empty")
        if model in {"audio8", "omnivoice"} and not reference_text.strip():
            raise HTTPException(
                status_code=422,
                detail=f"reference_text is required for {model}",
            )

        audio_bytes = await reference_audio.read()
        if not audio_bytes:
            raise HTTPException(status_code=422, detail="reference_audio must not be empty")

        worker = modal.Function.from_name(JOBS_APP_NAME, workers[model])
        if model in {"audio8", "omnivoice"}:
            call = await worker.spawn.aio(text, reference_text, audio_bytes)
        else:
            call = await worker.spawn.aio(text, audio_bytes)
        return {"call_id": call.object_id}

    @web_app.get("/result/{call_id}")
    async def poll_generation(call_id: str):
        function_call = modal.FunctionCall.from_id(call_id)
        try:
            result = await function_call.get.aio(timeout=0)
        except TimeoutError:
            return JSONResponse(
                status_code=202,
                content={
                    "status": "processing",
                    "message": "Генерация ещё выполняется.",
                },
            )
        except modal.exception.OutputExpiredError:
            raise HTTPException(status_code=404, detail="Generation result expired")

        if not isinstance(result, dict):
            raise HTTPException(status_code=500, detail="Generation returned an invalid result")
        audio = result.get("audio")
        metrics = result.get("metrics")
        if not isinstance(audio, bytes) or not isinstance(metrics, dict):
            raise HTTPException(status_code=500, detail="Generation returned invalid audio or metrics")

        required_metrics = (
            "inference_seconds",
            "audio_duration_seconds",
            "gpu_model",
            "gpu_peak_memory_allocated_bytes",
            "gpu_peak_memory_reserved_bytes",
        )
        if any(name not in metrics for name in required_metrics):
            raise HTTPException(status_code=500, detail="Generation metrics are incomplete")

        headers = {
            "Content-Disposition": 'attachment; filename="speech.wav"',
            "X-Inference-Seconds": f"{metrics['inference_seconds']:.6f}",
            "X-Audio-Duration-Seconds": f"{metrics['audio_duration_seconds']:.6f}",
            "X-GPU-Model": metrics["gpu_model"] or "unavailable",
            "X-GPU-Peak-Memory-Allocated-Bytes": str(
                metrics["gpu_peak_memory_allocated_bytes"] or 0
            ),
            "X-GPU-Peak-Memory-Reserved-Bytes": str(
                metrics["gpu_peak_memory_reserved_bytes"] or 0
            ),
        }

        return Response(
            content=audio,
            media_type="audio/wav",
            headers=headers,
        )

    return web_app
