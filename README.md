# vastai-cli

A small, agent-first CLI over the [Vast.ai REST API](https://docs.vast.ai/api-reference/introduction)
for renting and driving GPU instances. No SDK, no dependencies: a single Go
binary that speaks the documented HTTP endpoints directly, prints JSON by
default, never prompts, and can show you the exact request it is about to send.

Part of the [`pi-*` provider extension family](https://github.com/tungmv/pi-cpa-provider)
— the same pattern of a thin, scriptable wrapper an LLM agent can drive.

## Why another CLI

The official `vastai` Python CLI is large and printer-oriented. This one wraps
**only** the endpoints an agent needs, with defaults that fail loudly:

| Concern | Behaviour |
| --- | --- |
| Output | JSON on stdout (agents), `-o table` for humans, `--raw` for the untouched body |
| Rate limits | `429`/`5xx` retried with exponential backoff, honouring `Retry-After` |
| Creation | `--wait` refuses to hang on `exited`/`offline`/`unknown` — the documented poll trap |
| Mistakes | `--dry-run` prints method, URL, headers and body without spending money |
| Units | `--gpu-ram` is GB (the API takes MB) — converted for you |
| Return value | `create` maps `new_contract` to `instance_id` |
| Results | `exec`/`logs` poll the S3 `result_url` and print real text, not a link |
| Escape hatch | `raw <METHOD> <path> [--data JSON]` calls anything not wrapped yet |

## Install

```bash
git clone https://github.com/tungmv/vastai-cli
cd vastai-cli
make install            # -> ~/.local/bin/vastai-cli
```

Or just `go build -o vastai-cli .`.

## Auth

```bash
export VAST_API_KEY=...               # https://cloud.vast.ai/manage-keys/
vastai-cli auth set "$VAST_API_KEY"   # or persist it
vastai-cli me
```

Key lookup order: `--api-key` → `$VAST_API_KEY` → `~/.config/vastai-cli/config.json`
→ `~/.vast_api_key` (shared with the official CLI).

## Quick start

```bash
# 1. what is available, cheapest first
vastai-cli offers gpus
vastai-cli offers search --gpu RTX_4090 --max-price 0.5 --reliability 0.99

# 2. register the key you will ssh with (before creating!)
vastai-cli keys add ~/.ssh/id_ed25519.pub

# 3. rent, wait for running
vastai-cli instances create --offer 12345678 --image pytorch/pytorch:latest \
    --disk 30 --label train-1 --env "-p 8000:8000" --wait

# 4. use it
vastai-cli instances ssh 40000001
vastai-cli instances exec 40000001 nvidia-smi
vastai-cli instances logs 40000001 --tail 200

# 5. stop paying
vastai-cli instances destroy 40000001
```

## Commands

```
me                              account, balance, ssh key
keys list|add|delete            account SSH keys
offers search                   POST /api/v0/bundles with typed filters
offers show <offer_id>          details for one live offer
offers gpus                     aggregate: offers, min $/hr, max GPUs, VRAM
instances list [--status ...]   GET /api/v1/instances, all pages
instances get <id>              one instance
instances create --offer N      PUT /api/v0/asks/{N}
instances start|stop <id>       PUT /api/v0/instances/{id}
instances label <id> <text>     PUT /api/v0/instances/{id}
instances reboot <id>           PUT /api/v0/instances/reboot/{id}
instances destroy <id>          DELETE /api/v0/instances/{id}
instances wait <id>             poll until running or terminal
instances ssh <id>              print (or run) the ssh command
instances exec <id> <cmd...>    PUT /api/v0/instances/command/{id}
instances logs <id> [--tail N] [--filter S] [--daemon]
                                PUT /api/v0/instances/request_logs/{id}
raw <METHOD> <path>             anything else
auth set|show                   credential management
```

Global flags: `--api-key`, `--base-url`, `-o json|table`, `--raw`, `--dry-run`,
`--timeout`. Exit codes: `0` ok, `1` API/HTTP error, `2` usage error.

## Using it from an agent

`skills/vastai-api/SKILL.md` is a Claude-Code/pi style skill (YAML frontmatter
with a description that triggers on GPU-rental intent, then a task-ordered
runbook). Drop the `skills/vastai-api` directory into your agent's skill folder
and the agent gets the whole lifecycle, plus the traps (SSH key first, terminal
states, `new_contract`, stopped instances still bill disk).

## Notes / limits

- Wraps renter-side endpoints only. Volumes, templates, serverless and host
  operations are reachable with `raw`, documented at
  <https://docs.vast.ai/api-reference/openapi.yaml>.
- **GPU names are space-separated and case-sensitive in the filter**
  (`RTX 4090`). The docs' `RTX_4090` form silently matches nothing, so the CLI
  converts underscores for you on input; `offers gpus` lists the real names.
- The create endpoint returns the instance id as `new_contract`, not `id` —
  `instances create` normalises it to `instance_id`.
- `instances exec` only works on **stopped** instances (Vast's restriction); for
  running ones it tells you to use `instances ssh`. The API caps the command at
  512 characters and `onstart` at 4048.
- Some collection paths answer `301` to their trailing-slash form, and a `301`
  would drop a non-GET body, so redirects are followed manually, keeping the
  method, body and `Authorization` header. A redirect off the API host is
  refused rather than leaking the key.
- There is no offer-by-id endpoint; `offers show` scans two pages of the live
  listing (cheapest-first and most-expensive-first) and reports when an offer
  is gone.
- `instances ssh` only opens an interactive shell when stdout is a TTY;
  otherwise it prints the connection detail as JSON (agent-safe).
- Filters combine with AND. Dropping `verified`/`rentable` is sometimes the only
  way to see a specific offer in the listing.

## License

MIT — see [LICENSE](LICENSE).
