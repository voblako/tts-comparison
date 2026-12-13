# TTS comparison frontend

The frontend uploads the reference WAV once with the text and transcript. The
backend submits one job per model to the inference service, tracks progress,
and returns generated audio through its API.

## Local development

Start the backend and its local PostgreSQL/RustFS services using the
instructions in [`../backend/README.md`](../backend/README.md), then run:

```shell
cd frontend
npm run dev
```

Vite proxies `/api/*` to `http://127.0.0.1:3000`. To use another backend
directly, set `VITE_BACKEND_API_URL` before starting Vite.

## Production

The Compose `https` profile builds the frontend and serves it with Caddy at
`https://r3po.ru`; Caddy proxies API requests to the backend on the same origin.
See [`../backend/README.md`](../backend/README.md) for DNS and deployment steps.
