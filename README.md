# kv — Klaviyo CLI

Agentic-first CLI for the [Klaviyo API](https://developers.klaviyo.com/en/reference/api-overview). Single static binary, JSON output, designed for LLM tools like Claude Code and automation scripts.

## Install

```bash
# From source
go install github.com/nicolasacchi/kv/cmd/kv@latest

# Or download a release binary
# https://github.com/nicolasacchi/kv/releases
```

## Quick Start

```bash
# Configure API key
kv config add production --api-key pk_your_private_key
kv config use production

# Or use environment variable
export KLAVIYO_API_KEY=pk_your_private_key

# List campaigns
kv campaigns list --json

# Get a specific profile
kv profiles get 01ABC123

# Query metric aggregates
kv metrics aggregates METRIC_ID --measurements count --interval day --start 2024-06-01 --end 2024-06-30

# Campaign report (requires a conversion metric, e.g. Placed Order)
kv campaigns report CAMPAIGN_ID --conversion-metric-id METRIC_ID --timeframe last_30_days
```

## Authentication

API key resolution order (first non-empty wins):

1. `--api-key` flag
2. `KLAVIYO_API_KEY` env var
3. `KV_API_KEY` env var
4. `~/.config/kv/config.toml` — project from `--project` flag, then `default_project`

A `--project` that is not in the config file is an error, even when an environment key is set. When an environment key overrides the key of the `--project` you gave, a warning on stderr says so.

### Multi-project config

```toml
default_project = "production"

[projects.production]
api_key = "pk_abc123"

[projects.staging]
api_key = "pk_xyz789"
revision = "2026-10-15"
```

## Global Flags

| Flag | Default | Description |
|------|---------|-------------|
| `--api-key` | — | Klaviyo API key |
| `--project` | — | Named project from config |
| `--json` | false | Force JSON output (auto-enabled when piped) |
| `--jq` | — | gjson path filter (implies `--json`) |
| `--revision` | `2026-10-15` | API revision header |
| `--max-results` | — | Cap results. `0` = no cap, up to 50 pages (exits 1 with a warning if more pages exist). Unset: 100 when `CLAUDECODE` is set, else no cap. A cap that leaves rows out is noted on stderr |
| `--no-paginate` | false | First page only |
| `--raw` | false | Output raw JSON:API (no flattening) |
| `--verbose` | false | Request details to stderr |
| `--yes` / `--confirm` | false | Confirm destructive operations (deletes, suppress, merge, send, GDPR deletion) |
| `--dry-run` | false | Print the request that a write would send, body included, and exit without sending it |

## Output

- **TTY**: Human-readable tables (go-pretty)
- **Piped/non-TTY**: JSON automatically
- **`--json`**: Force JSON even on TTY
- **`--jq`**: Filter JSON with [gjson](https://github.com/tidwall/gjson) path syntax
- **`--raw`**: Output original JSON:API without flattening

```bash
# Get just campaign names
kv campaigns list --jq "#.name"

# Extract specific fields
kv campaigns list --jq '#.{id:id,name:name,status:status}'

# Single field from a get
kv flows get QQeuKd --jq "name"
```

### Exit Codes

| Code | Meaning |
|------|---------|
| 0 | Success |
| 1 | API error (4xx/5xx) |
| 2 | Auth error (401/403) |
| 3 | Validation (400, 409, 422, or arguments the API cannot accept) |
| 4 | Not found (404) |
| 5 | Rate limited (429) |
| 6 | Write refused — confirmation required (`write_locked`); re-run with `--yes` |

Fleet-canonical table (`clicore/cierrors.ExitCodeFor`). **Changed:** auth was `3`, now `2`; not-found was folded into `1`, now `4`; CLI usage errors surface via cobra (exit 1).

A blank argument or text flag, such as `profiles list --email "$EMAIL"` with the variable unset, exits 3 before any
request: it is never read as "not given". Only `--jq` and `--api-key` may be blank.

**Write-safety gate.** Every destructive verb — resource deletes (lists, segments,
flows, templates, campaigns, coupons, catalog, tags, webhooks), `profiles suppress`,
`profiles merge`, `campaigns send`, and the GDPR `privacy request-deletion` — refuses
unless `--yes`/`--confirm` is passed, exiting code `6` (`write_locked`). `--dry-run`
prints the request, body included, and sends nothing. Automation must pass `--yes` explicitly so
destructive intent is recorded on the command line.

### Error Output

Errors output structured JSON to stdout and human-readable text to stderr:

```json
{"error": "401: Missing or invalid private key.", "status": 401}
```

## Commands

### config

```bash
kv config add <name> --api-key <key> [--revision <rev>]   # Add project
kv config remove <name>                                    # Remove project
kv config list                                             # List all projects
kv config use <name>                                       # Set default
kv config current                                          # Show active project
```

### campaigns

With the default revision 2026-10-15 (omnichannel campaigns) `--status`/`--channel` are not filterable and `create` takes no channel; pass `--revision 2025-10-15` to get the legacy filters (channel defaulting to `email`). `create` works only with 2026-10-15 or later; it always sends one audience, because Klaviyo documents at least one as required, and no message.

```bash
kv campaigns list [--status Draft|Scheduled|Sent] [--channel email|sms]
kv campaigns get <ID>
kv campaigns create --name "My Campaign" [--include LIST_ID,SEGMENT_ID] [--exclude SEGMENT_ID]
kv campaigns put <file.json>              # Update from JSON file
kv campaigns clone <ID> [--name "New Name"]
kv campaigns send <ID> --yes              # WARNING: sends at once to real recipients; schedule in the Klaviyo UI
kv campaigns delete <ID> --yes
kv campaigns report <ID> --conversion-metric-id <METRIC_ID> \
  [--timeframe last_30_days] [--stats opens,clicks,open_rate]
```

### flows

```bash
kv flows list [--status draft|live|manual]
kv flows get <ID>
kv flows update <ID> --status live
kv flows delete <ID> --yes
kv flows report <ID> --conversion-metric-id <METRIC_ID> [--timeframe last_30_days]
```

### segments

```bash
kv segments list [--full]                 # without --full, definition is left out
kv segments get <ID>
kv segments create --name "Name" --definition '{"condition_groups":[]}'   # the condition groups are the content of the segment
kv segments update <ID> [--name "Name"] [--definition '<json>']
kv segments delete <ID> --yes
kv segments report <ID> [--timeframe last_30_days] [--stats total_members,members_added]
```

The segment report has its own statistics: `members_added`, `members_removed`, `net_members_changed`, `total_members` (all by default). Klaviyo allows 1 call per second, 2 per minute and 225 per day.

### metrics

```bash
kv metrics list [--integration <name>]
kv metrics get <ID>
kv metrics aggregates <ID> \
  --start 2024-06-01 --end 2024-06-30 \
  [--measurements count,unique] \
  [--interval day] \
  [--by '$flow,$message'] \
  [--filter 'equals(some_field,"value")'] \
  [--timezone UTC]
```

Measurements: `count`, `sum_value`, `unique` (an average is `sum_value` / `count`). Group a campaign by `$message`.

Prints one row per group: `{dimensions, dates, measurements}`. `dates` holds the start of each interval, so `dates[i]` belongs to `measurements.count[i]`. All pages of groups are read; `--max-results` caps the number of groups. As every row repeats `dates`, output with many groups and intervals is large: `--raw` prints the dates once, in `attributes.dates`, with the rows in `attributes.data`.

### events

```bash
kv events list [--metric-id <ID>] [--profile-id <ID>] [--since ISO] [--until ISO]
kv events get <ID>
kv events create --metric-name "Custom Event" --profile-email user@example.com \
  [--properties '{"key":"val"}']
kv events bulk-create --payload events.json
```

### profiles

```bash
kv profiles list [--email <email>] [--phone <phone>]
kv profiles get <ID>
kv profiles create --email user@example.com [--first-name Jane] [--last-name Doe] \
  [--phone +1234567890] [--properties '{"key":"val"}']
kv profiles update <ID> [--first-name Jane] [--properties '{"key":"val"}']
kv profiles suppress <ID|EMAIL> --yes       # with an ID, reads the address of the profile first
kv profiles merge --source <SOURCE_ID> --destination <DESTINATION_ID> --yes  # the source profile is deleted
```

### lists

```bash
kv lists list
kv lists get <ID>
kv lists create --name "My List"
kv lists update <ID> --name "New Name"
kv lists delete <ID> --yes
kv lists members <ID>
kv lists add-member <LIST_ID> --profile <PROFILE_ID>
kv lists remove-member <LIST_ID> --profile <PROFILE_ID> --yes
```

### catalog

```bash
kv catalog items list
kv catalog items get <ID>
kv catalog items create --payload item.json
kv catalog items update --payload item.json
kv catalog items delete <ID> --yes
kv catalog variants list <ITEM_ID>
kv catalog variants get <ID>
kv catalog variants create --payload variant.json
kv catalog variants update --payload variant.json
kv catalog variants delete <ID> --yes
```

### tags

```bash
kv tags list
kv tags get <ID>
kv tags create --name "Sale" [--group-id <ID>]
kv tags update <ID> --name "New Name"
kv tags delete <ID> --yes
kv tags assign <TAG_ID> --resource-type campaign --resource-id <ID>
kv tags remove <TAG_ID> --resource-type campaign --resource-id <ID> --yes
```

### templates

```bash
kv templates list [--full]                # without --full, html, text and amp are left out
kv templates get <ID>
kv templates create --name "Name" --html @file.html [--editor-type CODE|USER_DRAGGABLE]
kv templates update <ID> [--name "Name"] [--html '<html>' | --html @file.html]
kv templates clone <ID> [--name "Clone Name"]
kv templates delete <ID> --yes
kv templates render <ID> [--context '{"name":"Jane"}']
```

### webhooks

Requires Klaviyo Advanced KDP plan.

```bash
kv webhooks list
kv webhooks get <ID>
kv webhooks create --name "SMS events" --url https://example.com/hook --secret <KEY> --events event:klaviyo.sent_sms
kv webhooks update <ID> [--name "Name"] [--url URL] [--events topics] [--secret KEY]
kv webhooks delete <ID> --yes
```

### privacy (GDPR)

```bash
kv privacy request-deletion --email user@example.com --yes   # or --phone, not both
```

Klaviyo has no endpoint for the status of a request: look for the profile with `kv profiles list --email`.

### coupons

```bash
kv coupons list
kv coupons get <ID>
kv coupons create --external-id SUMMER2024 [--description "Summer sale"]
kv coupons update <ID> [--description "Updated"]
kv coupons delete <ID> --yes
kv coupons codes list <COUPON_ID>
kv coupons codes get <CODE_ID>
kv coupons codes create <COUPON_ID> --unique-code SAVE10 [--expires-at ISO]
kv coupons codes update <CODE_ID> [--status STATUS] [--expires-at ISO]
kv coupons codes delete <CODE_ID> --yes
```

### images

```bash
kv images list
kv images get <ID>
kv images upload --url https://example.com/image.jpg [--name "My Image"]
kv images update <ID> --name "New Name"
```

## Report Statistics

Available statistics for `campaigns report` and `flows report`:

| Stat | Description |
|------|-------------|
| `opens` | Total opens |
| `opens_unique` | Unique opens |
| `open_rate` | Open rate (0.0–1.0) |
| `clicks` | Total clicks |
| `clicks_unique` | Unique clicks |
| `click_rate` | Click rate (0.0–1.0) |
| `click_to_open_rate` | Click-to-open rate |
| `recipients` | Total recipients |
| `delivered` | Successfully delivered |
| `delivery_rate` | Delivery rate |
| `bounced` | Bounced count |
| `bounce_rate` | Bounce rate |
| `unsubscribes` | Unsubscribes |
| `unsubscribe_rate` | Unsubscribe rate |
| `spam_complaints` | Spam complaints |
| `conversion_rate` | Conversion rate |
| `conversions` | Conversion count |
| `conversion_value` | Conversion value |
| `revenue_per_recipient` | Revenue per recipient |

## JSON:API Flattening

Klaviyo uses JSON:API format. By default, `kv` flattens responses for easier consumption:

```json
// Raw JSON:API (--raw)
{"data": {"type": "flow", "id": "abc", "attributes": {"name": "Welcome", "status": "live"}}}

// Flattened (default)
{"id": "abc", "type": "flow", "name": "Welcome", "status": "live"}
```

Relationships are resolved: single relationships become `<name>_id`, arrays become `<name>_ids`.

Use `--raw` to get the original JSON:API response.

## Building

```bash
make build     # Build to ./bin/kv
make install   # Install to $GOPATH/bin
make test      # Run tests
```

## License

MIT
