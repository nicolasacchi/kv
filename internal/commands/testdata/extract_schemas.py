"""Print the compact extract of Klaviyo's OpenAPI file that bodies_test.go uses.

    curl -sSfLO https://raw.githubusercontent.com/klaviyo/openapi/main/openapi/stable.json
    python3 -I extract_schemas.py stable.json > klaviyo_schemas.json

For every request with a body it keeps the types, the required and allowed
fields and the closed sets of values. Large parts that kv never builds are cut
to their type.
"""

import json
import sys

OPERATIONS = """
POST campaigns
PATCH campaigns/{id}
POST campaign-clone
POST campaign-send-jobs
POST campaign-values-reports
PATCH flows/{id}
POST flow-values-reports
POST segments
PATCH segments/{id}
POST segment-values-reports
POST metric-aggregates
POST events
POST event-bulk-create-jobs
POST profiles
PATCH profiles/{id}
POST profile-suppression-bulk-create-jobs
POST profile-merge
POST lists
PATCH lists/{id}
DELETE lists/{id}
POST lists/{id}/relationships/profiles
DELETE lists/{id}/relationships/profiles
POST catalog-items
PATCH catalog-items/{id}
DELETE catalog-items/{id}
POST catalog-variants
PATCH catalog-variants/{id}
DELETE catalog-variants/{id}
POST tags
PATCH tags/{id}
DELETE tags/{id}
POST tags/{id}/relationships/campaigns
POST tags/{id}/relationships/flows
POST tags/{id}/relationships/lists
POST tags/{id}/relationships/segments
DELETE tags/{id}/relationships/campaigns
DELETE tags/{id}/relationships/flows
DELETE tags/{id}/relationships/lists
DELETE tags/{id}/relationships/segments
POST templates
PATCH templates/{id}
DELETE templates/{id}
POST template-clone
POST template-render
POST webhooks
PATCH webhooks/{id}
DELETE webhooks/{id}
POST data-privacy-deletion-jobs
POST coupons
PATCH coupons/{id}
DELETE coupons/{id}
POST coupon-codes
PATCH coupon-codes/{id}
DELETE coupon-codes/{id}
POST images
PATCH images/{id}
DELETE campaigns/{id}
DELETE flows/{id}
DELETE segments/{id}
"""

# Fields cut to their type, by the last two names of their path.
CUT = {
    ("attributes", "messages"),
    ("definition", "condition_groups"),
    ("definition", "body"),
    ("definition", "styles"),
    ("attributes", "location"),
    ("data", "meta"),
}


def compact(spec, schema, path=()):
    while "$ref" in schema:
        node = spec
        for part in schema["$ref"][2:].split("/"):
            node = node[part]
        schema = node
    if "oneOf" in schema:
        return {"oneOf": [compact(spec, s, path) for s in schema["oneOf"]]}
    out = {k: schema[k] for k in ("type", "enum", "nullable") if k in schema}
    if path[-2:] in CUT:
        return out
    if "items" in schema:
        out["items"] = compact(spec, schema["items"], path)
    if "properties" in schema:
        if schema.get("required"):
            out["required"] = schema["required"]
        out["properties"] = {
            k: compact(spec, v, path + (k,)) for k, v in schema["properties"].items()
        }
    return out


def main():
    with open(sys.argv[1]) as f:
        spec = json.load(f)
    lines = []
    for line in OPERATIONS.split("\n"):
        if not line:
            continue
        method, path = line.split()
        operation = spec["paths"]["/api/" + path][method.lower()]
        schema = None
        if "requestBody" in operation:
            (content,) = operation["requestBody"]["content"].values()
            schema = compact(spec, content["schema"])
        lines.append(json.dumps(line) + ":" + json.dumps(schema, separators=(",", ":")))
    source = "github.com/klaviyo/openapi, openapi/stable.json (MIT License, Copyright (c) 2022 Klaviyo)"
    print('{"source":' + json.dumps(source) + ',\n"revision":' + json.dumps(spec["info"]["version"]) + ',\n"operations":{')
    print(",\n".join(lines))
    print("}}")


main()
