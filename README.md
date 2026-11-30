# Dory

Dory is a small self-hosted translation API: a Go service plus a static site, packaged as one [CoGS](https://github.com/irgipaulius/cogs) app. Opus-MT models run in a local CTranslate2 process. The default target is English. Language detection stays in Go. Text that is already in the target language is returned unchanged.

The public site is a landing page (an original cartoon fish, API examples, a try-it box). Operators use `/admin` on the API host for tokens, usage, a country map, and runtime controls.

The UI is `dory.hyperreader.eu`. The API is `dory-api.hyperreader.eu`.

## Layout

CoGS expects the app at the repository root: `cogs.app.toml`, `cmd/app`, `migrations/`, `public/`, `wrangler.toml`, `package.json`. `deploy_mode` is `pull`: a push to `main` builds the UI on Cloudflare Workers Builds, then CoGS builds and swaps the API for that commit. Pull mode needs the host's one-time Workers Builds GitHub App (`docs/deploy.md` in CoGS).

```bash
cogs add irgipaulius/dory --mode pull --zone hyperreader.eu --page dory
```

The committed `git_repo` stays `owner/dory`. `cogs add` rewrites the host copy of `cogs.app.toml` (zone, page, git repo). It does not rewrite `wrangler.toml`, and validate requires that file's route to equal `page_subdomain.zone`. Both are `dory.hyperreader.eu`.

Models are published CTranslate2 conversions of Helsinki-NLP Opus-MT (CC-BY 4.0). The catalog is `scripts/models.tsv`.

## Run

```bash
app serve -env .env
app migrate -env .env
```

CoGS writes `COGS_LISTEN`, `COGS_DB_PATH`, `COGS_SESSION_SECRET`, and the public URLs. On first boot Dory appends `DORY_ADMIN_USER` (default `admin`), `DORY_ADMIN_PASSWORD_HASH`, and `DORY_INTERNAL_TOKEN` when they are missing, and logs the new password and internal token once. Nothing after that boot prints them again.

`GET /health` returns 200 as soon as the process is up. The body reports `models_ready` and `engine` (`building`, `ready`, or `error`). CoGS swaps the release on that 200. It does not wait for the compiler.

`POST /v1/translate` returns 503 with `Retry-After` until a model is loaded.

## Engine

`requires_check` only proves `c++`, CMake, Ninja, OpenBLAS, and SentencePiece are installed. It does not compile anything. CoGS may install the `requires_freebsd`, `requires_debian`, `requires_alpine`, or `requires_darwin` packages. It refuses if that install would upgrade or remove something already on the host.

On `serve`, a background job builds CTranslate2 **v4.9.1** (commit `88e735a`) with Ninja, OpenBLAS, no MKL, and no Ruy (`nice -n 10 ninja -j2`) into `data/engine/`, then compiles `engine/dory_engine.cc`. There is no Python runtime. The tree survives release swaps and is not part of the SQLite backup. A finished prefix is reused.

The worker is one process, `data/engine/dory-engine`, on `data/engine/worker.sock`. It loads each model once and stays running. Compute type is FLOAT32 (INT8 files are dequantized; OpenBLAS has no INT8 GEMM here) with beam 2 and 1 thread. A 4-core host should stay at 1 and should not go above 2 unless you mean to. The Go process is the only thing that accepts HTTP; loopback is not treated as trusted, because the Cloudflare tunnel also connects to `127.0.0.1`. Internal callers send `DORY_INTERNAL_TOKEN` and no `CF-Ray` header.

## API

| Method | Path | Auth |
|---|---|---|
| GET | `/health` | none |
| GET | `/`, `/docs`, `/openapi.json` | none |
| POST | `/v1/translate`, `/v1/detect`, GET `/v1/languages` | token, internal token, or anonymous try-it |
| POST | `/v1/access-requests` | anonymous, rate limited |
| GET | `/admin`, `/admin/api/*` | admin session; mutating calls also send `X-CSRF-Token` |

Anonymous try-it is on by default: 10 requests and 2 000 characters an hour per IP, one string at a time. Friends request a token; approving one shows the secret once.

```bash
curl -s https://dory-api.hyperreader.eu/v1/translate \
  -H 'Authorization: Bearer TOKEN' \
  -H 'content-type: application/json' \
  -d '{"q":"Schöner Platz zum frei stehen.","source":"de","target":"en"}'
```

A repeat of the same call is a cache hit (`X-Dory-Cache: hit`) and does not wake the worker. Cache rows expire (24h unless an admin changes it). Request logs store country, sizes, and status. They do not store source or translated text unless the privacy toggle is on, and then only until a short TTL.

## Tests

```bash
go test ./...
CGO_ENABLED=0 go build -o dist/dory ./cmd/app
```

The default test run does not compile CTranslate2 or download models.
