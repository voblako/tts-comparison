# Speech generation on Modal

The `src/tts_jobs.py` app provides queued GPU workers for the five
models in `TTS_test.ipynb`: Audio-8, ZONOS3 Mini, VoxCPM2, OmniVoice, and VoXtream3.
Each model has its own Modal Function and model-cache Volume. A model is loaded
once per container and its downloads are committed to the corresponding Volume.

The job Functions are capped at one container and one input per container.
This allows at most one active generation per model (up to five generations
across the app), while additional jobs remain queued. To raise this limit,
change `MAX_CONTAINERS_PER_MODEL` in `src/tts_jobs.py`.
The HTTP app separately preserves the Modal example's `max_inputs=100` limit.

Deploy the workers before the HTTP app:

```shell
cd inference
export MODAL_IMAGE_BUILDER_VERSION=2025.06
modal deploy src/tts_jobs.py
modal deploy src/tts_webapp.py
```

Submit a job as multipart form data. The reference audio should be a WAV file;
Audio-8 and OmniVoice also require its transcript.

```shell
curl -X POST "$MODAL_URL/generate" \
  -F "model=audio8" \
  -F "text=Гражданин, покиньте опасную зону!" \
  -F "reference_text=Раз, два, три, четыре, пять, вышел зайчик погулять." \
  -F "reference_audio=@reference.wav"
```

The response contains a `call_id`. Poll the result endpoint until it returns
the WAV audio (HTTP 200). While generation is running, it returns HTTP 202
with `{"status":"processing","message":"Генерация ещё выполняется."}`.
The completed WAV response includes `X-Inference-Seconds`,
`X-Audio-Duration-Seconds`, `X-GPU-Model`,
`X-GPU-Peak-Memory-Allocated-Bytes`, and
`X-GPU-Peak-Memory-Reserved-Bytes` headers. The inference time excludes queue
wait, model loading, preprocessing, and WAV encoding; calculate RTF as
`X-Inference-Seconds / X-Audio-Duration-Seconds`. GPU memory values are bytes
reported by PyTorch's CUDA allocator and include the model's resident memory.

```shell
curl "$MODAL_URL/result/$CALL_ID" --output speech.wav
```

Use one of these `model` values: `audio8`, `zonos3-mini`, `voxcpm2`,
`omnivoice`, or `voxtream3`. For ZONOS3 Mini, VoxCPM2, and VoXtream3,
`reference_text` may be omitted.