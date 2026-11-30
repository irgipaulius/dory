# Dory

Dory is a small self-hosted translation API: a Go service plus a static site, packaged as one [CoGS](https://github.com/irgipaulius/cogs) app. Opus-MT models run in a local CTranslate2 process. The default target is English. Language detection stays in Go. Text that is already in the target language is returned unchanged.

The public site is a landing page (an original cartoon fish, API examples, a try-it box). Operators use `/admin` on the API host for tokens, usage, a country map, and runtime controls.

Hostnames in this repository are placeholders (`dory.example.com`, `dory-api.example.com`).

## Layout

CoGS expects the app at the repository root: `cogs.app.toml`, `cmd/app`, `migrations/`, `public/`, `wrangler.toml`, `package.json`. `deploy_mode` is `pull`: a push to `main` builds the UI on Cloudflare Workers Builds, then CoGS builds and swaps the API for that commit. Pull mode needs the host's one-time Workers Builds GitHub App (`docs/deploy.md` in CoGS).

```bash
cogs add irgipaulius/dory --mode pull --zone example.com --page dory
```

The committed `git_repo` stays `owner/dory`. `cogs add` rewrites the host copy of `cogs.app.toml` (zone, page, git repo). It does not rewrite the committed `wrangler.toml`. Validate requires that file's route to equal `page_subdomain.zone`. A host on another zone needs a commit whose route matches, then a fresh add if the first install never passed validate.

Models are the Helsinki-NLP Opus-MT Marian zips (CC-BY 4.0), converted on the host to CTranslate2 int8. The catalog is `scripts/models.tsv`.

## Run

```bash
app serve -env .env
app migrate -env .env
```

CoGS writes `COGS_LISTEN`, `COGS_DB_PATH`, `COGS_SESSION_SECRET`, and the public URLs. On first boot Dory appends `DORY_ADMIN_USER` (default `admin`), `DORY_ADMIN_PASSWORD_HASH`, and `DORY_INTERNAL_TOKEN` when they are missing, and logs the new password and internal token once. Nothing after that boot prints them again.

`GET /health` returns 200 as soon as the process is up. The body reports `models_ready` and `engine` (`building`, `ready`, or `error`). CoGS swaps the release on that 200. It does not wait for the compiler.

`POST /v1/translate` returns 503 with `Retry-After` until a model is loaded.

## Engine

`requires_check` only proves the compiler, CMake, OpenBLAS, NumPy, and pybind11 are installed. It does not compile anything. CoGS may install the `requires_freebsd`, `requires_debian`, `requires_alpine`, or `requires_darwin` packages. It refuses if that install would upgrade or remove something already on the host.

On `serve`, a background job builds CTranslate2 **v4.9.1** from source into `data/engine/` (`-j1`, OpenBLAS, no MKL) and converts the pinned Opus-MT zips to int8. The tree survives release swaps and is not part of the SQLite backup. A finished engine is reused.

The worker is one process on `data/engine/worker.sock`, niced, with 1 intra-thread and 1 inter-thread. A 4-core host should stay at 1. The admin panel can raise it. The Go process is the only thing that accepts HTTP; loopback is not treated as trusted, because the Cloudflare tunnel also connects to `127.0.0.1`. Internal callers send `DORY_INTERNAL_TOKEN` and no `CF-Ray` header.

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
curl -s https://dory-api.example.com/v1/translate \
  -H 'Authorization: Bearer TOKEN' \
  -H 'content-type: application/json' \
  -d '{"q":"Schöner Platz zum frei stehen.","source":"de","target":"en"}'
```

A repeat of the same call is a cache hit (`X-Dory-Cache: hit`) and does not wake the worker. Cache rows expire (24h unless an admin changes it). Request logs store country, sizes, and status. They do not store source or translated text unless the privacy toggle is on, and then only until a short TTL.

## Tests

```bash
go test ./...
CGO_ENABLED=0 go build -o dist/dory ./cmd/app
python3 -m unittest scripts/test_worker.py
```

The default test run does not compile CTranslate2 or download models.
