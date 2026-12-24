#!/usr/bin/env bash
# M15: what LiteLLM's proxy adds to a request beside what Switchboard adds,
# under Q1's passthrough protocol on one machine (`make bench-outside`).
#
# Arms, one gateway running at a time, each run in a fresh container:
#   direct       the generator straight to the fake provider
#   switchboard  this commit's image, every feature off
#   litellm-1    the LiteLLM proxy, one worker
#   litellm-2    the same with one worker per CPU it may use, the number
#                LiteLLM's production page gives for a bare container
#
# Gateways get GATEWAY_CPUS and MEMORY; the generator and the fake provider
# share LOAD_CPUS in every arm. On this kind of VM two neighbouring logical
# CPUs are one physical core, so the sets are chosen not to split a core.
# Each pass rotates the arm order by one. A run is never retried: requests
# that fail or are dropped are counted, and the renderer calls a run
# saturated, not slow, by the rules in PLAN.md (M15).
#
# Raw files go to eval/results/m15-outside/pass-<n>/<arm>-<mode>-<rate>.json
# (with the samples), beside <...>.container.json (CPU and peak memory from
# the container's cgroup). About an hour: LiteLLM takes 20 to 40 s to start.
# Nothing else may run on the machine meanwhile.
#
#   eval/bench/outside.sh                               # make bench-outside
#   PASSES=1 RATES=50 DURATION=5s OUT=/tmp/o eval/bench/outside.sh   # smoke
set -euo pipefail

cd "$(dirname "$0")/../.."

rates=${RATES:-10 50 200}
modes=${MODES:-nonstream stream}
passes=${PASSES:-3}
duration=${DURATION:-20s}
warmup=${WARMUP:-10s}
gateway_cpus=${GATEWAY_CPUS:-2,3}
load_cpus=${LOAD_CPUS:-0,1}
memory=${MEMORY:-8g}
read -r -a arms <<<"${ARMS:-direct switchboard litellm-1 litellm-2}"
out=${OUT:-eval/results/m15-outside}

litellm_version=v1.115.0
litellm_image=ghcr.io/berriai/litellm@sha256:985c86adab944dc7d8dc88ff8a1b8d325c221b196c965ab1747f29eb5a33fc07
switchboard_image=switchboard:bench-outside
overhead_header=x-litellm-overhead-duration-ms
key=sk-bench # a throwaway on loopback, in both gateways' configs
fake_latency=20ms fake_tokens=30 fake_interval=5ms
fake_addr=127.0.0.1:19101
gateway_addr=127.0.0.1:18080
command="${OUT:+OUT=$OUT }ARMS='${arms[*]}' RATES='$rates' MODES='$modes' PASSES=$passes DURATION=$duration WARMUP=$warmup GATEWAY_CPUS=$gateway_cpus LOAD_CPUS=$load_cpus MEMORY=$memory eval/bench/outside.sh"

for d in "$duration" "$warmup"; do
	[[ $d =~ ^[0-9]+s$ ]] || { echo "outside: durations are whole seconds (30s), got $d" >&2; exit 2; }
done
for addr in "$fake_addr" "$gateway_addr"; do
	if (exec 3<>"/dev/tcp/${addr%:*}/${addr##*:}") 2>/dev/null; then
		echo "outside: $addr is already in use; stop whatever listens there" >&2
		exit 1
	fi
done

logs=$(mktemp -d "${TMPDIR:-/tmp}/switchboard-outside.XXXXXX")
container=switchboard-outside-$$
fake_pid=""
cleanup() {
	local status=$?
	docker rm -f "$container" >/dev/null 2>&1 || true
	[[ -n $fake_pid ]] && kill "$fake_pid" 2>/dev/null || true
	[[ $status -eq 0 ]] || echo "outside: failed; logs in $logs" >&2
	exit "$status"
}
trap cleanup EXIT

commit=$(git rev-parse --short HEAD)
if ! git diff --quiet HEAD -- . ':(exclude)eval/results' ||
	[[ -n $(git ls-files --others --exclude-standard -- . ':(exclude)eval/results') ]]; then
	commit+=-dirty
fi
date=$(date -u +%Y-%m-%dT%H:%M:%SZ)

CGO_ENABLED=0 go build -trimpath -o bin/switchboard ./cmd/switchboard
docker build -q -t "$switchboard_image" . >/dev/null
docker image inspect "$litellm_image" >/dev/null 2>&1 || docker pull -q "$litellm_image" >/dev/null

taskset -c "$load_cpus" bin/switchboard fake-provider --listen "$fake_addr" --latency "$fake_latency" \
	--tokens "$fake_tokens" --token-interval "$fake_interval" >"$logs/fake.log" 2>&1 &
fake_pid=$!

chat() { # chat <addr>: one request, to know that the target answers
	curl -fsS -m 5 -o /dev/null -H "Authorization: Bearer $key" -H 'Content-Type: application/json' \
		"http://$1/v1/chat/completions" -d '{"model":"fake","messages":[{"role":"user","content":"ready?"}]}' 2>/dev/null
}
wait_ready() { # wait_ready <name> <addr>
	local i
	for i in $(seq 1 480); do
		chat "$2" && return 0
		sleep 0.25
	done
	echo "outside: $1 at $2 not answering after two minutes" >&2
	docker logs "$container" >"$logs/container.log" 2>&1 || true
	return 1
}
wait_ready fake-provider "$fake_addr"

start_gateway() { # start_gateway <arm>
	local limits=(--network host --cpuset-cpus "$gateway_cpus" --memory "$memory")
	case $1 in
	switchboard)
		docker run -d --name "$container" "${limits[@]}" \
			-v "$PWD/eval/bench/outside-switchboard.yaml:/config.yaml:ro" \
			-e SWITCHBOARD_CONFIG=/config.yaml -e SWITCHBOARD_LISTEN="$gateway_addr" \
			"$switchboard_image" >/dev/null
		;;
	litellm-*)
		# The price map is read from the image instead of downloaded.
		docker run -d --name "$container" "${limits[@]}" \
			-v "$PWD/eval/bench/outside-litellm.yaml:/config.yaml:ro" \
			-e LITELLM_MASTER_KEY="$key" -e LITELLM_LOG=ERROR -e LITELLM_MODE=PRODUCTION \
			-e LITELLM_LOCAL_MODEL_COST_MAP=True \
			"$litellm_image" --config /config.yaml --host "${gateway_addr%:*}" --port "${gateway_addr##*:}" \
			--num_workers "${1#litellm-}" >/dev/null
		;;
	*) echo "outside: unknown arm $1" >&2; return 2 ;;
	esac
	wait_ready "$1" "$gateway_addr"
}
cgroup=""
cpu_usec() { awk '/^usage_usec/ { print $2 }' "$cgroup/cpu.stat"; }

run() { # run <arm> <mode> <rate> <dir>
	local arm=$1 mode=$2 rate=$3 base=$4/$1-$2-$3 target=$fake_addr flags=()
	[[ $mode == stream ]] && flags+=(--stream)
	[[ $arm == litellm-* ]] && flags+=(--overhead-header "$overhead_header")
	if [[ $arm != direct ]]; then
		target=$gateway_addr
		start_gateway "$arm"
		cgroup=/sys/fs/cgroup$(cut -d: -f3 "/proc/$(docker inspect -f '{{.State.Pid}}' "$container")/cgroup")
	fi
	taskset -c "$load_cpus" bin/switchboard bench --url "http://$target" --model fake --key "$key" \
		${flags[@]+"${flags[@]}"} --rate "$rate" --duration "$duration" --warmup "$warmup" --samples \
		--label "$(basename "$base")" --out "$base.json" &
	local bench_pid=$!
	if [[ $arm != direct ]]; then
		# CPU over the measured window, from the end of the warm-up to the
		# end of the schedule.
		local t0 t1 c0 c1
		sleep "$warmup"
		t0=$EPOCHREALTIME c0=$(cpu_usec)
		sleep "$duration"
		t1=$EPOCHREALTIME c1=$(cpu_usec)
		wait "$bench_pid"
		awk -v t0="$t0" -v t1="$t1" -v c0="$c0" -v c1="$c1" -v peak="$(<"$cgroup/memory.peak")" \
			-v anon="$(awk '/^anon / { print $2 }' "$cgroup/memory.stat")" 'BEGIN {
			printf "{\n  \"window_seconds\": %.3f,\n  \"cpu_seconds\": %.3f,\n  \"peak_memory_bytes\": %.0f,\n  \"anon_bytes_after\": %.0f\n}\n",
				t1 - t0, (c1 - c0) / 1e6, peak, anon }' >"$base.container.json"
		docker logs "$container" >"$logs/$(basename "$4")-$(basename "$base").log" 2>&1
		docker rm -f "$container" >/dev/null
	else
		wait "$bench_pid"
	fi
}

mkdir -p "$out"
rm -rf "$out"/pass-* "$out/meta.json"
for pass in $(seq 1 "$passes"); do
	dir=$out/pass-$pass
	mkdir -p "$dir"
	for rate in $rates; do
		for mode in $modes; do
			for i in "${!arms[@]}"; do
				run "${arms[(i + pass - 1) % ${#arms[@]}]}" "$mode" "$rate" "$dir"
			done
		done
	done
done

cores=$(lscpu -p=CPU,CORE | awk -F, '!/^#/ { printf "%sCPU %s on core %s", (n++ ? ", " : ""), $1, $2 }')
cat >"$out/meta.json" <<JSON
{
  "commit": "$commit",
  "date": "$date",
  "command": "$command",
  "passes": $passes,
  "arms": [$(printf '"%s", ' "${arms[@]}" | sed 's/, $//')],
  "gateway_cpus": "$gateway_cpus",
  "load_cpus": "$load_cpus",
  "memory_limit": "$memory",
  "topology": "$cores",
  "litellm": {
    "version": "$litellm_version",
    "image": "$litellm_image"
  },
  "fake_provider": {
    "latency": "$fake_latency",
    "tokens": $fake_tokens,
    "token_interval": "$fake_interval"
  }
}
JSON
echo "outside: results in $out (logs in $logs). Run 'make results' to render RESULTS.md." >&2
