#!/usr/bin/env bash
# M14: is the semantic cache's threshold a property of the embedding model
# or of one build of it? (`make eval-cache-port`.) Embeds the Q3 pair sets
# with the fp32, fp16 and int8 ONNX exports of all-MiniLM-L6-v2 pinned in
# models.json, under Node in the wasm runtime a browser uses (fp32 and int8
# in the native runtime too), and with Ollama again as the noise floor.
# About six minutes on four cores, plus the downloads (160 MB of models;
# the npm packages take about 475 MB of disk).
#
# Ollama is the one at $OLLAMA_URL if that is set, else a container of the
# version Q3's workflow pins. Raw files go to eval/results/m14-cache-port/;
# `make results` renders RESULTS.md.
#
#   eval/cacheport/run.sh                              # make eval-cache-port
#   eval/cacheport/run.sh --limit 60 --out /tmp/port   # a 20 s smoke
set -euo pipefail

cd "$(dirname "$0")/../.."

ollama_image=ollama/ollama:0.40.11
ollama_volume=switchboard-bench-ollama
container=
cleanup() {
	if [[ -n $container ]]; then
		docker stop "$container" >/dev/null 2>&1 || true
	fi
}
trap cleanup EXIT

# No package needs its install script here; onnxruntime-node's would
# download GPU libraries.
npm ci --ignore-scripts --no-audit --no-fund --prefix eval/cacheport >/dev/null
node eval/cacheport/fetch.mjs eval/cacheport/models

if [[ -z ${OLLAMA_URL:-} ]]; then
	container=switchboard-port-ollama-$$
	docker run -d --rm --name "$container" -v "$ollama_volume:/root/.ollama" -p 127.0.0.1::11434 "$ollama_image" >/dev/null
	OLLAMA_URL=http://127.0.0.1:$(docker port "$container" 11434/tcp | head -n1 | sed 's/.*://')
	for _ in $(seq 1 100); do
		curl -fsS -o /dev/null "$OLLAMA_URL/api/version" 2>/dev/null && break
		sleep 0.1
	done
fi
export OLLAMA_URL
curl -fsS -m 600 -o /dev/null "$OLLAMA_URL/api/pull" -d '{"model":"all-minilm","stream":false}'

mkdir -p bin
go build -o bin/switchboard ./cmd/switchboard
bin/switchboard eval cache-port "$@"
