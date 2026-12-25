# CLAUDE.md — kv (Klaviyo CLI)

Agent reference for Claude Code. `kv` is a Go CLI covering the full Klaviyo REST API. Single binary, JSON output, automatic pagination.

## Auth Setup

```bash
# Option 1: Environment variable (recommended for agents)
export KLAVIYO_API_KEY=pk_your_private_key

# Option 2: Config file
kv config add production --api-key pk_your_private_key
kv config use production

# Option 3: Per-command flag
kv campaigns list --api-key pk_your_private_key
```

Resolution order: `--api-key` flag > `KLAVIYO_API_KEY` env > `KV_API_KEY` env > `~/.config/kv/config.toml`. An unknown `--project` always fails; a known one overridden by an env key warns on stderr

## Output Contract

- Default (piped/non-TTY): **flattened JSON** — `id` and `type` merged into attributes, no nesting
- `--json`: force JSON on TTY
- `--raw`: original JSON:API format (nested `data.attributes`)
- `--jq <path>`: gjson filter (NOT jq syntax). Examples: `#.name`, `#.{id:id,name:name}`, `0.email`
- Errors: `{"error": "401: message", "status": 401}` to stdout, human text to stderr

## Exit Codes

| Code | Meaning |
|------|---------|
| 0 | Success |
| 1 | Other error (5xx, network, CLI usage) |
| 2 | Auth error (401, 403) |
| 3 | Validation (400, 409, 422, or arguments the API cannot accept: refused before any request) |
| 4 | Not found (404) |
| 5 | Rate limited (429) |
| 6 | Write refused, confirmation required (`write_locked`) |

## Global Flags

```
--api-key STRING      API key override
--project STRING      Named project from config
--json                Force JSON output
--jq STRING           gjson path filter (implies --json)
--revision STRING     API revision header (default: 2026-10-15)
--max-results INT     Cap total results (0 = no cap, max 50 pages; unset: 100 under CLAUDECODE, else no cap)
--no-paginate         First page only
--raw                 Skip JSON:API flattening
--verbose             Log request/response to stderr
--yes / --confirm     Confirm destructive verbs
--dry-run             Print any state-changing request (method, path, body) and exit 0 without sending; reads still run
```

## Gotchas

- `--dry-run` is enforced in the client layer for every command: writes are previewed (body included, secrets and addresses masked), never sent. `gate()` lets a dry run go on to the client. Report/aggregate/render POSTs are read-only (`PostRead`) and still run. Retries: network errors and 5xx only for idempotent methods and read-only POSTs; 429 for all; Retry-After capped at 60s

- `--jq` uses **gjson** syntax, NOT jq. Array iteration: `#.field`. Object extraction: `#.{a:a,b:b}`
- Default revision 2026-10-15 = omnichannel campaigns: `campaigns list` takes no `--status`/`--channel` filter (not filterable); `create` takes no channel, and sends one audience (empty without `--include`/`--exclude`) and no message. With `--revision` < 2026-10-15 the legacy list filter (channel defaulting to email) is kept, and `create` is refused
- Report commands (`campaigns report`, `flows report`) **require** `--conversion-metric-id`; `segments report` has no conversion metric and its own statistics, and is limited to 2 calls per minute and 225 per day
- `metrics aggregates` **requires** `--start` and `--end`
- `campaigns send` always sends at once; `--send-at` is refused (exit 3). Schedule in the Klaviyo UI
- `profiles suppress` needs an address: with a profile ID, kv reads the address first, also with `--dry-run`
- `webhooks` endpoints require Klaviyo Advanced KDP plan (403 without it)
- Pagination is automatic, capped at 50 pages: if more pages exist the rows fetched are printed, a warning goes to stderr and the exit code is 1 (kind `truncated`) — narrow with filters. Use `--max-results N` to cap or `--no-paginate` for first page only
- When a cap (`--max-results`, or the 100-row CLAUDECODE default) leaves rows out, a note goes to stderr
- Klaviyo accepts some writes with an empty 202 (events, bulk jobs, privacy): kv prints `null` and exits 0
- A `config.toml` that cannot be parsed is an error for every `config` command; `config add` never overwrites it
- Rate limits (429) are auto-retried with `Retry-After` header, up to 3 retries

## Command Reference

### config

```bash
kv config add <name> --api-key <key> [--revision <rev>]
kv config remove <name>
kv config list
kv config use <name>
kv config current
```

### campaigns

```bash
kv campaigns list [--status draft|scheduled|sent] [--channel email|sms]
# Output: [{id, type, name, status, created_at, send_time, ...}]

kv campaigns get <ID>
# Output: {id, type, name, status, ...}

kv campaigns create --name "Name" [--include LIST_ID,SEGMENT_ID] [--exclude SEGMENT_ID]
kv campaigns put <file.json>
kv campaigns clone <ID> [--name "New Name"]
kv campaigns send <ID> --yes  # WARNING: sends at once to real recipients
kv campaigns delete <ID> --yes

kv campaigns report <ID> --conversion-metric-id <METRIC_ID> \
  [--timeframe last_30_days] \
  [--start ISO --end ISO] \
  [--stats opens,clicks,open_rate]
# Output: {id, type, results: [{groupings: {...}, statistics: {...}}]}
```

### flows

```bash
kv flows list [--status draft|live|manual]
# Output: [{id, type, name, status, trigger_type, created, updated}]

kv flows get <ID>
kv flows update <ID> --status draft|live|manual
kv flows delete <ID> --yes

kv flows report <ID> --conversion-metric-id <METRIC_ID> \
  [--timeframe last_30_days] [--stats opens,clicks]
```

### segments

```bash
kv segments list [--full]
# Output: [{id, type, name, created, updated, is_active}]; definition only with --full (or segments get)

kv segments get <ID>
kv segments create --name "Name" --definition '{"condition_groups":[]}'   # the condition groups are the content of the segment
kv segments update <ID> [--name "Name"] [--definition '<json>']
kv segments delete <ID> --yes

kv segments report <ID> [--timeframe last_30_days] [--stats total_members,members_added]
# Statistics: members_added, members_removed, net_members_changed, total_members (default: all)
```

### metrics

```bash
kv metrics list [--integration <name>]
# Output: [{id, type, name, integration: {name, category}, created}]

kv metrics get <ID>

kv metrics aggregates <METRIC_ID> \
  --start 2024-06-01 --end 2024-06-30 \
  [--measurements count,unique,sum_value] \
  [--interval hour|day|week|month] \
  [--by '$flow,$message'] \
  [--filter 'equals(field,"value")'] \
  [--timezone UTC]
# Output: [{dimensions: [...], dates: [ISO, ISO, ...], measurements: {count: [N, N, ...]}}]
# dates[i] belongs to measurements.<name>[i]; every page of groups is read, --max-results caps the groups
# Many groups: --raw prints the dates once (attributes.dates, rows in attributes.data) and is much smaller
```

### events

```bash
kv events list [--metric-id <ID>] [--profile-id <ID>] [--since ISO] [--until ISO]
# Output: [{id, type, datetime, event_properties: {...}}]

kv events get <ID>

kv events create --metric-name "Name" --profile-email user@example.com \
  [--properties '{"key":"val"}']
kv events bulk-create --payload events.json
```

### profiles

```bash
kv profiles list [--email <email>] [--phone <phone>]
# Output: [{id, type, email, first_name, last_name, properties: {...}}]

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
# Output: [{id, type, name, created, updated}]

kv lists get <ID>
kv lists create --name "Name"
kv lists update <ID> --name "New Name"
kv lists delete <ID> --yes
kv lists members <LIST_ID>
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
# Output: [{id, type, name, tag-group_id}]

kv tags get <ID>
kv tags create --name "Name" [--group-id <ID>]
kv tags update <ID> --name "New Name"
kv tags delete <ID> --yes
kv tags assign <TAG_ID> --resource-type campaign --resource-id <ID>
kv tags remove <TAG_ID> --resource-type campaign --resource-id <ID> --yes
```

### templates

```bash
kv templates list [--full]
# Output: [{id, type, name, editor_type, created, updated}]; html, text and amp only with --full (or templates get)
kv templates get <ID>
kv templates create --name "Name" --html @file.html [--editor-type CODE|USER_DRAGGABLE]
kv templates update <ID> [--name "Name"] [--html '<html>' | --html @file.html]
kv templates clone <ID> [--name "Clone Name"]
kv templates delete <ID> --yes
kv templates render <ID> [--context '{"name":"Jane"}']
```

### webhooks

Requires Advanced KDP plan.

```bash
kv webhooks list
kv webhooks get <ID>
kv webhooks create --name "SMS events" --url https://example.com/hook --secret <KEY> --events event:klaviyo.sent_sms
kv webhooks update <ID> [--name "Name"] [--url URL] [--events topics] [--secret KEY]
kv webhooks delete <ID> --yes
```

### privacy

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

## Common Patterns

```bash
# Find a metric ID for "Placed Order" (common conversion metric)
kv metrics list --jq '#(name=="Placed Order").id'

# Campaign performance summary
kv campaigns list --jq '#.{id:id,name:name,status:status}' --max-results 10

# Get daily order counts for last week
kv metrics aggregates METRIC_ID --measurements count --interval day \
  --start 2024-06-01 --end 2024-06-08

# Campaign report with conversion data
CONVERSION_METRIC=$(kv metrics list --jq '#(name=="Placed Order").id' | tr -d '"')
kv campaigns report CAMPAIGN_ID --conversion-metric-id $CONVERSION_METRIC \
  --stats opens,click_rate,conversion_rate,conversions

# Profile lookup by email
kv profiles list --email user@example.com --jq '0'

# Flow performance grouped by message
kv flows report FLOW_ID --conversion-metric-id METRIC_ID \
  --timeframe last_30_days --stats recipients,open_rate,click_rate
```

## Report Statistics

Available for `campaigns report` and `flows report`:

```
opens, opens_unique, open_rate, clicks, clicks_unique, click_rate,
click_to_open_rate, recipients, delivered, delivery_rate, bounced,
bounce_rate, bounced_or_failed, bounced_or_failed_rate, unsubscribes,
unsubscribe_rate, unsubscribe_uniques, spam_complaints, spam_complaint_rate,
conversion_rate, conversions, conversion_uniques, conversion_value,
average_order_value, revenue_per_recipient, failed, failed_rate
```

## Timeframe Keys

For report `--timeframe` flag:

```
today, yesterday, last_7_days, last_30_days, last_90_days,
last_3_months, last_12_months, last_365_days, last_year,
last_week, last_month, this_week, this_month, this_year
```

## Filter Syntax

Klaviyo filter expressions used in list commands:

```
equals(field,"value")
greater-or-equal(field,value)
less-or-equal(field,value)
and(expr1,expr2)
```

## Project Structure

```
cmd/kv/main.go              Entry point, exit code mapping
internal/client/client.go    HTTP client, retry, pagination
internal/client/jsonapi.go   JSON:API flattening
internal/client/errors.go    APIError type
internal/commands/*.go       Cobra command definitions
internal/config/config.go    TOML config, key resolution
internal/output/output.go    TTY detection, format dispatch
internal/output/table.go     go-pretty table rendering
internal/output/filter.go    gjson filtering
```

## Building & Testing

```bash
make build     # ./bin/kv
make install   # $GOPATH/bin/kv
make test      # go test ./...
```

`internal/commands/bodies_test.go` compares the body of every write verb, dry run included, with
`testdata/klaviyo_schemas.json`, an extract of Klaviyo's OpenAPI file. A new verb needs a case there;
when `DefaultRevision` changes, make the extract again with `testdata/extract_schemas.py`.
