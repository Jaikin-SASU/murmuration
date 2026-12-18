# Reproduce the inference smoke test

This is a single-node, sequential test through the OpenAI-compatible gateway, the agent proxy and Ollama. It measures the full round trip, including prompt processing and transport. One warm-up is excluded. The same prompt is repeated, so caching can affect the measurements. Results do not establish multi-node scaling or model quality.

Start Ollama locally. In the repository root, run these commands in separate terminals as indicated.

```sh
ollama pull smollm2:135m
make build
bin/murmur server --addr 127.0.0.1:8080
```

```sh
bin/murmur agent --server http://127.0.0.1:8080 --listen 127.0.0.1:11435 --advertise-url http://127.0.0.1:11435 --presence free
```

```sh
python3 bench/inference.py --model smollm2:135m --runs 7
```

The example binds to loopback. For an authenticated gateway set MURMUR_TOKEN in the benchmark environment. For a dedicated benchmark node use free. For an interactive macOS or Windows workstation use auto. It checks system input inactivity at each heartbeat. After five minutes without input the node becomes idle. Recent input or an unsuccessful probe marks it active. This affects new routing decisions only. Run the Windows agent inside the interactive user session.

## Observations

- [Apple M5 Pro, 24 GB, macOS arm64](mac.json) · Ollama 0.40.23 · SmolLM2 135M · 7 measured requests · 131 ms median. The ratio of completion tokens to elapsed wall time is about 374 tokens/s.
- [Linux x86_64 virtual runner](linux.json) · AMD EPYC 7763 host · Ollama 0.40.23 · SmolLM2 135M · 7 measured requests · 617 ms median, about 96 output tokens/s. [CI run](https://github.com/Jaikin-SASU/murmuration/actions/runs/50210043436).

Both machines ran separate single-node experiments using the same model digest `9077fe9d2ae1a4a41a868836b56b8163731a8fe16621397028c2c76f838c6907`. The machines were never in the same pool. The shared runner has constrained resources and results vary across runs.

Output token counts come from the gateway usage field. Always compare individual runs and record the hardware, Ollama version, model digest and concurrency before interpreting results.
