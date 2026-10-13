#!/usr/bin/env python3
"""Exercise only the local showcase demo: real process crash + durable rescue."""
import re
import subprocess
import time
import urllib.error
import urllib.parse
import urllib.request

BASE = "http://127.0.0.1:8082"

def sql(query):
    return subprocess.check_output([
        "docker", "exec", "showcase-postgres-1", "psql", "-U", "showcase",
        "-d", "showcase", "-Atc", query,
    ], text=True).strip()

class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *args):
        return None

def post(token, origin=None):
    request = urllib.request.Request(BASE + "/kill", data=urllib.parse.urlencode({"token": token}).encode())
    request.add_header("Origin", origin or BASE)
    try:
        return urllib.request.build_opener(NoRedirect).open(request, timeout=5).status
    except urllib.error.HTTPError as error:
        return error.code

page = urllib.request.urlopen(BASE, timeout=5).read().decode()
token = re.search(r'name="token" value="([0-9a-f]+)"', page).group(1)
assert post("wrong") == 403
assert post(token, "https://evil.example") == 403

deadline = time.monotonic() + 40
while time.monotonic() < deadline:
    active = sql("SELECT id,attempt FROM conveyor_jobs WHERE queue='demo' AND state='running' AND started_at > now()-interval '1 second' ORDER BY id LIMIT 1")
    if active:
        job_id, attempt = map(int, active.split("|"))
        status = post(token)
        if status == 409:
            continue
        assert status == 303, status
        break
    time.sleep(0.2)
else:
    raise AssertionError("no running demo job to crash")

assert post(token) == 429
print(f"Killed real demo worker during job {job_id}, attempt {attempt}; repeated kill => 429", flush=True)
deadline = time.monotonic() + 40
while time.monotonic() < deadline:
    state, attempts = sql(f"SELECT state,attempt FROM conveyor_jobs WHERE id={job_id}").split("|")
    if state == "completed":
        assert int(attempts) > attempt
        break
    time.sleep(0.5)
else:
    raise AssertionError(f"job {job_id} did not recover: {state}/{attempts}")

errors = sql(f"SELECT error FROM conveyor_job_errors WHERE job_id={job_id}")
assert "lease" in errors.lower(), errors
print(f"PASS: same job {job_id} completed on attempt {attempts}; lease-loss error persisted", flush=True)
for path in ("/jobs/1/retry", "/jobs/1/cancel", "/jobs/1/discard"):
    request = urllib.request.Request(BASE + path, data=b"")
    try:
        urllib.request.urlopen(request, timeout=5)
        raise AssertionError("public admin mutation is mounted")
    except urllib.error.HTTPError as error:
        assert error.code in (404, 405), error.code
print("PASS: no public retry/cancel/discard routes")
