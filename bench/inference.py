"""Measure single-user, end-to-end inference through an already running gateway."""
import argparse
import json
import os
import platform
import statistics
import time
from urllib.request import Request, urlopen


def measure(url, model, count):
    payload = json.dumps({
        "model": model, "stream": False, "max_tokens": 64, "temperature": 0,
        "messages": [{"role": "user", "content": "List the numbers 1 through 100 in order."}],
    }).encode()
    headers = {"Content-Type": "application/json"}
    if os.getenv("MURMUR_TOKEN"):
        headers["Authorization"] = "Bearer " + os.environ["MURMUR_TOKEN"]
    request = Request(url.rstrip("/") + "/v1/chat/completions", payload, headers)
    runs = []
    for _ in range(count + 1):
        start = time.perf_counter()
        with urlopen(request, timeout=120) as response:
            result = json.load(response)
        elapsed = time.perf_counter() - start
        tokens = result["usage"]["completion_tokens"]
        if not result["choices"][0]["message"]["content"] or tokens <= 0:
            raise RuntimeError("empty response or missing usage")
        runs.append({"latency_ms": round(elapsed * 1000, 3), "output_tokens": tokens})
    warmup = runs.pop(0)
    return {
        "client": platform.system() + " " + platform.machine(), "model": model,
        "concurrency": 1, "warmup": warmup, "runs": runs,
        "median_ms": statistics.median(x["latency_ms"] for x in runs),
        "output_tokens_per_second": round(1000 * sum(x["output_tokens"] for x in runs)
                                          / sum(x["latency_ms"] for x in runs), 2),
    }


if __name__ == "__main__":
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("--url", default="http://127.0.0.1:8080")
    cli.add_argument("--model", default="smollm2:135m")
    cli.add_argument("--runs", type=int, default=7)
    args = cli.parse_args()
    if args.runs < 1:
        cli.error("--runs must be positive")
    print(json.dumps(measure(args.url, args.model, args.runs), indent=2))
