---
name: vastai-api
description: "Rent and drive Vast.ai GPU instances straight from the REST API with vastai-cli — search offers, create, start, stop and destroy instances, read logs, manage SSH keys, check balance. Use when a task needs a GPU box (training, inference, batch jobs) or when asked about Vast.ai cost, offers or running instances. Triggers: rent a GPU, vast.ai, H100, A100, RTX 4090, GPU cloud, spin up a GPU, kill my instance, GPU bill."
---

# vastai-cli

Agent-first CLI over the Vast.ai REST API (`https://console.vast.ai/api/v0`).
JSON out, no SDK, no extra dependencies. Every command takes the global flags
`--api-key`, `--base-url`, `-o json|table`, `--raw`, `--dry-run`, `--timeout`.

Install the binary once per machine:

```bash
curl -fsSL https://raw.githubusercontent.com/tungmv/vastai-cli/main/install.sh | sh
# or: git clone https://github.com/tungmv/vastai-cli && cd vastai-cli && make install
```

## 0. Auth (once)

```bash
export VAST_API_KEY=...        # or:
vastai-cli auth set "$VAST_API_KEY"
vastai-cli me                  # verifies the key, prints id/email/balance
```

Key precedence: `--api-key` > `$VAST_API_KEY` > `~/.config/vastai-cli/config.json`
> `~/.vast_api_key` (shared with the official `vastai` CLI). If the API key
lives in a password manager, read it from there rather than pasting it.

SSH keys must be registered on the account **before** creating an instance,
otherwise the box comes up unreachable:

```bash
vastai-cli keys list
vastai-cli keys add ~/.ssh/id_ed25519.pub
```

## 1. Budget check

```bash
vastai-cli me                       # balance
vastai-cli instances list           # current burn
```

A balance of `0.00` means every create will fail — say so before renting
instead of retrying.

## 2. Find an offer

```bash
vastai-cli offers gpus                                  # cheapest GPU families
vastai-cli offers search --gpu RTX_4090 --max-price 0.5 \
     --reliability 0.99 --num-gpus 1 --limit 3
vastai-cli offers search --gpu H100 --num-gpus 8 --disk 200 --order dlperf_per_dphtotal --dir desc
```

Prices are total $/hr for the machine (`dph_total`). `--gpu-ram` is GB (the CLI
converts to the MB the API wants). Copy an offer `id` from the output — that is
the value `create --offer` takes.

GPU names are space-separated and case-sensitive in the filter. The CLI
converts the docs' `RTX_4090` form, but `offers gpus` is the authoritative list.

## 3. Create

```bash
vastai-cli instances create --offer 12345678 \
  --image pytorch/pytorch:latest \
  --disk 30 --label "train-run-1" \
  --env "-p 8000:8000" \
  --onstart "pip install -r /workspace/req.txt" \
  --wait
```

`--wait` polls until `actual_status=running` and fails fast on terminal states
(`exited`, `offline`, `unknown`, `error`) instead of hanging. The instance id is
returned as `instance_id` (the API calls it `new_contract`). Use
`--template <hash_id>` to base the instance on a Vast template, `--offer-file body.json`
for full control, `--dry-run` to print the exact HTTP request.

**Confirm with the user before the first create of a session**: renting spends
real money. `--dry-run` first when in doubt.

## 4. Connect

```bash
vastai-cli instances ssh 12345678            # interactive ssh (TTY only)
vastai-cli instances ssh 12345678 --print    # just the command + jupyter token
vastai-cli instances logs 12345678 --tail 200
```

`exec` exists (`instances exec <id> <cmd>`) but Vast only allows it on **stopped**
instances; on a running box use `instances ssh <id>` and run the command there.
`logs` uploads to S3 and returns a `result_url`; the CLI polls it and prints
real text. `--tail` (1-20000) is the number of lines printed, `--filter` greps
the whole log server-side first, `--daemon` switches to Vast's system log.

## 5. Lifecycle

```bash
vastai-cli instances list --status running
vastai-cli instances get 12345678
vastai-cli instances label 12345678 "job-42"
vastai-cli instances stop 12345678      # keeps disk, stops billing GPU
vastai-cli instances start 12345678
vastai-cli instances reboot 12345678
vastai-cli instances destroy 12345678   # irreversible: always confirm with the user first
```

## 6. Anything else

```bash
vastai-cli raw GET /api/v0/users/current
vastai-cli raw PUT /api/v0/instances/12345 --data '{"label":"x"}'
```

`raw` is the escape hatch for endpoints this CLI does not wrap (templates,
volumes, serverless, billing). Full schema:
<https://docs.vast.ai/api-reference/openapi.yaml>.

## Rules of thumb

- Always `--dry-run` a `create` first when the balance is low; cost per hour is
  `dph_total` and billing is per second.
- GPU names in a filter are **space-separated and case-sensitive**: `RTX 4090`.
  Run `offers gpus` to see real names.
- Destroy, never leave idle: a stopped instance still bills disk.
- Prefer `ssh_direct` runtype (default here) — the proxy adds latency.
- Verify `keys list` is non-empty before the first create of a session.
- `instances exec` is **stopped-instances only**; on a running instance use
  `instances ssh <id>` and run the command there.
- `offers show <id>` scans the live listing; if it reports the offer is gone,
  re-run `offers search` (it was taken or is filtered out of the default view).
