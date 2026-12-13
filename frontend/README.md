# TTS comparison frontend

The frontend sends the entered text, reference transcript, and WAV reference
audio to all four inference models. Each model is submitted independently and
its result is polled until the WAV and inference metrics are returned. The
ranking step keeps each model's call ID and metrics alongside its assigned
place for the later backend integration.

Run the frontend locally. It uses the deployed Modal inference app by default:

```shell
cd frontend
npm run dev
```

To use a different inference URL, set `VITE_INFERENCE_API_URL` before starting
Vite. The Modal app must allow the local frontend origin. Its default CORS
origins are `http://localhost:5173` and `http://localhost:4173`.

```shell
cd inference
modal deploy src/tts_webapp.py
```

The final ranking is currently held in frontend state. There is no backend
submission endpoint wired up yet; the collected payload includes each model,
call ID, rank, and the inference time, audio duration, GPU model, and GPU
memory metrics.
