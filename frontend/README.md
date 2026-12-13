# TTS comparison frontend

The frontend runs locally and talks only to the local Go backend. It uploads
the reference WAV once with the text and transcript. The backend submits one
job per model to the inference service, tracks progress, and returns generated
audio through its own API.

Start the backend and its local PostgreSQL/RustFS services using the instructions
in [`../backend/README.md`](../backend/README.md), then run:

```shell
cd frontend
npm run dev
```

By default, the frontend uses `http://127.0.0.1:3000`. To change that address,
set `VITE_BACKEND_API_URL` before starting Vite. The frontend does not call the
Modal inference URL directly.
