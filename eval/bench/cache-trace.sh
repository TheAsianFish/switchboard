#!/usr/bin/env bash
# M14: one seeded, repeat-heavy streaming load through one gateway with
# the exact cache off and on (`make bench-cache-trace`), recorded request
# by request so it can be replayed. Every run sends the same prompts at the
# same offsets: 30% of requests reuse one of 50 prompts, the rest are
# unique. The fake provider's first token takes 20 ms, as in Q1.
#
#   off     X-Switchboard-Cache: off
#   on      X-Switchboard-Cache: exact, Redis flushed first
#   off-2   off again: how far two identical runs differ
#
# Raw files go to eval/results/m14-cache-trace/; `make results` renders
# RESULTS.md. About three and a half minutes.
#
#   eval/bench/cache-trace.sh                          # make bench-cache-trace
#   DURATION=5s WARMUP=2s OUT=/tmp/t eval/bench/cache-trace.sh   # a quick smoke
set -euo pipefail

cd "$(dirname "$0")/../.."

rate=${RATE:-200}
duration=${DURATION:-60s}
warmup=${WARMUP:-5s}
repeat=${REPEAT:-0.3}
pool=50
seed=${SEED:-1}
fake_latency=20ms
fake_tokens=30
fake_interval=5ms
fake_addr=127.0.0.1:19101
gateway_addr=127.0.0.1:18080
redis_image=redis:8
out=${OUT:-eval/results/m14-cache-trace}
command="${OUT:+OUT=$OUT }RATE=$rate DURATION=$duration WARMUP=$warmup REPEAT=$repeat SEED=$seed eval/bench/cache-trace.sh"

for addr in "$fake_addr" "$gateway_addr"; do
	if (exec 3<>"/dev/tcp/${addr%:*}/${addr##*:}") 2>/dev/null; then
		echo "cache-trace: $addr is already in use; stop whatever listens there" >&2
		exit 1
	fi
done

logs=$(mktemp -d "${TMPDIR:-/tmp}/switchboard-trace.XXXXXX")
pids=()
redis=switchboard-trace-redis-$$
cleanup() {
	local status=$?
	for pid in ${pids[@]+"${pids[@]}"}; do
		kill "$pid" 2>/dev/null || true
		wait "$pid" 2>/dev/null || true
	done
	docker stop "$redis" >/dev/null 2>&1 || true
	if [[ $status -ne 0 ]]; then
		echo "cache-trace: failed; server logs in $logs" >&2
	fi
	exit "$status"
}
trap cleanup EXIT

wait_healthy() { # wait_healthy <name> <addr>
	for _ in $(seq 1 100); do
		curl -fsS -o /dev/null "http://$2/healthz" 2>/dev/null && return 0
		sleep 0.1
	done
	echo "cache-trace: $1 at $2 not healthy after 10 s" >&2
	return 1
}

commit=$(git rev-parse --short HEAD)
if ! git diff --quiet HEAD -- . ':(exclude)eval/results' ||
	[[ -n $(git ls-files --others --exclude-standard -- . ':(exclude)eval/results') ]]; then
	commit+=-dirty
fi
date=$(date -u +%Y-%m-%dT%H:%M:%SZ)

go build -o bin/switchboard ./cmd/switchboard
docker run -d --rm --name "$redis" -p 127.0.0.1::6379 "$redis_image" >/dev/null
SWITCHBOARD_REDIS_URL=redis://127.0.0.1:$(docker port "$redis" 6379/tcp | head -n1 | sed 's/.*://')/0
export SWITCHBOARD_REDIS_URL
for _ in $(seq 1 50); do
	docker exec "$redis" redis-cli ping >/dev/null 2>&1 && break
	sleep 0.1
done
bin/switchboard fake-provider --listen "$fake_addr" --latency "$fake_latency" \
	--tokens "$fake_tokens" --token-interval "$fake_interval" >"$logs/fake.log" 2>&1 &
pids+=($!)
wait_healthy fake-provider "$fake_addr"
SWITCHBOARD_CONFIG=eval/bench/cache-trace.yaml bin/switchboard serve >"$logs/gateway.log" 2>&1 &
pids+=($!)
wait_healthy gateway "$gateway_addr"

mkdir -p "$out"
for run in off on off-2; do
	docker exec "$redis" redis-cli flushall >/dev/null
	directive=off
	[[ $run == on ]] && directive=exact
	bin/switchboard bench --url "http://$gateway_addr" --model fake --key sk-bench --stream \
		--rate "$rate" --duration "$duration" --warmup "$warmup" \
		--repeat "$repeat" --repeat-pool "$pool" --seed "$seed" --cache "$directive" \
		--label "cache-$run" --log "$out/$run.jsonl.gz" --out "$out/$run.json"
done

cat >"$out/meta.json" <<JSON
{
  "commit": "$commit",
  "date": "$date",
  "command": "$command",
  "redis": "$redis_image",
  "fake_provider": {
    "latency": "$fake_latency",
    "tokens": $fake_tokens,
    "token_interval": "$fake_interval"
  }
}
JSON
echo "cache-trace: results in $out. Run 'make results' to render RESULTS.md." >&2
