#!/usr/bin/env python3
"""Vendor one Atlassian OpenAPI specification, pruned to two tiers.

    python3 dev/fetch-spec.py <contract>       one contract
    python3 dev/fetch-spec.py --all            every contract below

This is a GENERATOR, run by hand. No test may call it: `go test ./...` runs
with no network, which is not negotiable.

Two traps, both of which look like success:

  * developer.atlassian.com answers HTTP 200 with an HTML shell for ANY path,
    including ones that do not exist. The real documents live under
    dac-static.atlassian.com. So this checks the BYTES -- that the response
    parses as JSON and carries a "paths" key -- and never the status code.
  * GitLab's spec is at doc/api/openapi/openapi_v2.yaml; the openapi.yaml its
    own docs name is a 404. Not fetched here -- D10 vendors nothing for
    GitLab, whose document omits paths the adapter demonstrably calls -- but
    recorded so nobody rediscovers it.

Pruned in two tiers, because one tier is vacuous. Pruning to only the paths we
call would make "every path we call exists in the spec" true by construction,
which is the shape of both corpus blind spots this repo records: a check that
passes while grading none of the code it names.

  Tier 1, complete:  every path template and method the server offers, keys
                     only. This is what gives the report its bite.
  Tier 2, detailed:  parameters and response field names, for our paths only.

Provenance -- source URL, upstream info.version, fetch date -- is written into
every file, because a golden expires quietly and staleness should be readable
in the file rather than inferred from git.
"""

import datetime
import json
import os
import sys
import urllib.request

ATLASSIAN = "https://dac-static.atlassian.com"

# Each contract's FULL url. It was a shared base plus a path, which stopped
# working the moment a non-Atlassian vendor arrived: GitHub publishes its
# description from its own repository, not from dac-static.
SPECS = {
    "jira-dc-11":       ATLASSIAN + "/server/jira/platform/jira_software_dc_11002_swagger.v3.json",
    "bitbucket-dc-10":  ATLASSIAN + "/server/bitbucket/10.4.swagger.v3.json",
    "confluence-dc-10": ATLASSIAN + "/server/confluence/10.2.18.swagger.v3.json",
    "jira-cloud":       ATLASSIAN + "/cloud/jira/platform/swagger-v3.v3.json",
    "confluence-cloud": ATLASSIAN + "/cloud/confluence/openapi-v2.v3.json",
    "bitbucket-cloud":  ATLASSIAN + "/cloud/bitbucket/swagger.v3.json",
    # GitHub's is measured as the most complete of the three vendors -- all
    # eleven paths the adapters call are documented -- and still gates nothing,
    # because Atlassian's is the most complete of the three and was wrong in
    # both directions. See D8.1.
    "github-saas-v3":   "https://raw.githubusercontent.com/github/rest-api-description/main/descriptions/api.github.com/api.github.com.json",
}

# Tier 2 detail is kept for path prefixes the adapters actually call. A prefix
# rather than a path list: the templates carry parameter names we do not want
# to duplicate here, and the point of tier 2 is depth where we look, not a
# second copy of the inventory.
DETAIL_PREFIXES = (
    "/rest/api/2/", "/rest/api/3/", "/rest/api/1.0/", "/rest/api/latest/",
    "/rest/api/", "/wiki/rest/api/",
    # GitHub's paths carry no version prefix at all.
    "/repos/", "/users/", "/user",
)

OUT_DIR = os.path.join("tests", "fixtures", "specs")


def fetch(url):
    req = urllib.request.Request(url, headers={"User-Agent": "antler-fetch-spec"})
    with urllib.request.urlopen(req, timeout=120) as r:
        return r.read()


def check_bytes(raw, url):
    """Reject an HTML shell served with a 200, which is the documented trap."""
    try:
        doc = json.loads(raw)
    except Exception as e:
        head = raw[:120].decode("utf-8", "replace")
        raise SystemExit(
            "%s did not return JSON (%s).\n  first bytes: %r\n"
            "  developer.atlassian.com answers 200 with HTML for any path; use dac-static."
            % (url, e, head))
    if not isinstance(doc, dict) or "paths" not in doc:
        raise SystemExit("%s parsed as JSON but carries no \"paths\" key" % url)
    return doc


def prune(doc, url):
    paths = doc.get("paths") or {}
    tier1 = {}
    detail = {}
    for tmpl, ops in sorted(paths.items()):
        if not isinstance(ops, dict):
            continue
        methods = sorted(m.upper() for m in ops
                         if m.lower() in ("get", "put", "post", "delete", "patch", "head"))
        if not methods:
            continue
        tier1[tmpl] = methods
        if tmpl.startswith(DETAIL_PREFIXES):
            per = {}
            for m in methods:
                op = ops.get(m.lower()) or {}
                names = []
                for p in (op.get("parameters") or []):
                    if isinstance(p, dict) and p.get("name"):
                        names.append(p["name"])
                per[m] = sorted(set(names))
            detail[tmpl] = per
    info = doc.get("info") or {}
    servers = [s.get("url", "") for s in (doc.get("servers") or []) if isinstance(s, dict)]
    return {
        "provenance": {
            "source": url,
            "version": info.get("version", ""),
            "title": info.get("title", ""),
            "servers": servers,
            "fetched": datetime.date.today().isoformat(),
            "note": "Pruned by dev/fetch-spec.py. Tier 1 (paths+methods) is complete; "
                    "tier 2 (detail) covers the prefixes the adapters call. "
                    "Presence here is weak evidence and absence is none: see D9.",
        },
        "paths": tier1,
        "detail": detail,
    }


def one(name):
    if name not in SPECS:
        raise SystemExit("unknown contract %r; known: %s" % (name, ", ".join(sorted(SPECS))))
    url = SPECS[name]
    raw = fetch(url)
    doc = check_bytes(raw, url)
    out = prune(doc, url)
    os.makedirs(OUT_DIR, exist_ok=True)
    dest = os.path.join(OUT_DIR, name + ".json")
    with open(dest, "w", encoding="utf-8") as f:
        json.dump(out, f, indent=1, sort_keys=True)
        f.write("\n")
    print("%-18s %5d paths  %8d bytes raw -> %6d pruned  version %s"
          % (name, len(out["paths"]), len(raw), os.path.getsize(dest),
             out["provenance"]["version"] or "(none)"))


if __name__ == "__main__":
    args = sys.argv[1:]
    if not args:
        raise SystemExit(__doc__)
    for n in (sorted(SPECS) if args[0] == "--all" else args):
        one(n)
