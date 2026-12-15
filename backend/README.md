# Local backend

The Go backend is the only service the frontend calls. It saves the user's
generation request and reference voice in PostgreSQL/S3, creates five model
generation records, submits the jobs to the configured inference service,
polls their results, and stores WAV files and metrics. Rankings are saved as
five separate rows after all five generations complete.

## Run locally

Optionally copy `.env.example` to `.env` and override credentials or service
addresses. Compose reads `.env` automatically:

```shell
cd backend
cp .env.example .env
# Edit .env if needed.
docker compose up -d --build --wait
```

RustFS's local console is at `http://localhost:9001`. Its development
credentials default to `tts-local-access` / `tts-local-secret-2026`. The
backend is built as a container, waits until PostgreSQL and RustFS are healthy,
then creates its configured bucket and database tables on startup. The API is
available at `http://127.0.0.1:3000`.

Then start the Vite frontend from `frontend/` with `npm run dev`. The backend
listens on `127.0.0.1:3000`; PostgreSQL and RustFS ports are also bound to
loopback. Their addresses, credentials, the inference URL, and allowed local
frontend origins can be changed in `.env`. For external PostgreSQL set
`DB_HOST`, `DB_PORT`, `DB_NAME`, `DB_USER`, and `DB_PASSWORD`; for external
S3-compatible storage set `S3_ENDPOINT`, `S3_ACCESS_KEY`, `S3_SECRET_KEY`,
`S3_BUCKET`, `S3_REGION`, and `S3_USE_SSL`. Use hostnames and ports reachable
from inside the backend container, not `localhost` for a service running on
the host. `DB_NAME`, `DB_USER`, and `DB_PASSWORD` also initialize the bundled
PostgreSQL container on first startup; changing them later does not rewrite
credentials in its existing persistent volume.

## Frontend and public HTTPS

The optional Caddy service serves the frontend and reverse-proxies `/api/*`
and `/health` to the backend. Both use the same origin, so the browser does
not need cross-origin API access. The frontend image is built from
`frontend/Dockerfile` as part of Compose.

Before enabling Caddy:

1. Point the `r3po.ru` A record at the VPS public IPv4 address. If it has an
   AAAA record, it must point to this VPS too.
2. Allow inbound TCP ports 80 and 443 on the VPS and its firewall.
3. If `.env` does not exist, copy `.env.example` to `.env`; otherwise edit the
   existing file. The default `FRONTEND_ORIGINS` already allows `https://r3po.ru`;
   adjust it if you use a different frontend hostname.
4. Start the stack with Caddy enabled:

   ```shell
   docker compose --profile https up -d --build --wait
   ```

Caddy obtains and renews a publicly trusted certificate automatically. Its
certificate data is persisted in the `caddy_data` volume.
The backend remains bound to `127.0.0.1:3000` on the host; public web and API
traffic goes through Caddy at `https://r3po.ru`.

For local development, start the backend stack without the `https` profile,
then run `npm run dev` in `frontend/`. Vite proxies `/api/*` to
`http://127.0.0.1:3000`. To use another backend directly, set
`VITE_BACKEND_API_URL` before starting Vite.

## Stored records

- `voices`: source filename, transcript, and S3 object key for the uploaded
  reference audio.
- `generation_requests`: exact text and reference transcript submitted to the
  inference workers, plus overall status.
- `generations`: one row per model, with the Modal call ID, status, generated
  audio S3 key, and inference/GPU metrics.
- `generation_ranks`: one row per generation with a unique rank from 1 to 4
  within its request.

The original reference WAV is uploaded from the browser to the backend once.
The backend stores it in RustFS and sends it to the five inference workers itself.
Generated WAVs remain in S3; audio playback is streamed from the backend API.
Pending and running inference calls are resumed when the backend restarts.

## API

- `POST /api/generation-requests` — multipart `text`, `reference_text`, and
  `reference_audio`; returns the request and its five queued generations.
- `GET /api/generation-requests/{requestID}` — request and per-model status,
  errors, and metrics.
- `POST /api/generation-requests/{requestID}/generations/{generationID}/retry`
  — retry one failed model using the saved reference voice.
- `GET /api/generations/{generationID}/audio` — stream a completed WAV from
  backend storage.
- `POST /api/generation-requests/{requestID}/rankings` — save all five
  `{generation_id, rank}` entries.
- `GET /api/leaderboard` — aggregated model scores from all saved rankings.

For each generation, the leaderboard first calculates
`((5 - rank) / 4) / (inference_seconds / audio_duration_seconds)`, then
averages those per-generation scores for each model. Rank 1 maps to 1.0 and
rank 5 maps to 0.0. Only completed generations with saved rankings and valid
duration metrics are included; models with no ratings are returned without a
score.
